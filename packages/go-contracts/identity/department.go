package identity

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
)

// Defaults and bounds of the Gateway-owned FastDB department lookup, matching
// the removed apps/gateway/src/department-resolver.ts.
const (
	departmentDefaultTimeoutMS  = 10_000
	departmentDefaultCacheTTLMS = 5 * 60_000
	// departmentMaxIDs bounds how many department ids one token may carry. The
	// token is caller-controlled, and every id becomes a bound parameter in the
	// query, so an unbounded list is an unbounded query.
	departmentMaxIDs = 100
	// departmentCacheMaxEntries bounds the cache a caller can grow by presenting
	// many distinct (but individually valid) department ids.
	departmentCacheMaxEntries = 4096
)

// DepartmentMatch is the platform department a WeCom department maps to.
type DepartmentMatch struct {
	DepartmentID   int
	DepartmentName string
}

// DepartmentResolver decorates a resolved user with its platform department.
//
// It is applied after claim mapping, because it needs the raw WeCom department
// ids the mapping extracted. A nil resolver leaves the user untouched.
type DepartmentResolver interface {
	Resolve(ctx context.Context, user contracts.UserContext) (contracts.UserContext, error)
}

// FastDBDepartmentResolverOptions configures the lookup.
type FastDBDepartmentResolverOptions struct {
	// ServiceURL is the FastDB query endpoint.
	ServiceURL string
	// AccessToken authorises the query.
	AccessToken string
	// Database is the FastDB database name to query.
	Database string
	// Mapping is the department claim mapping; its OnNoMatch decides what an
	// unmatched department means.
	Mapping contracts.DepartmentClaimMapping
	// Timeout bounds one query (default 10s).
	Timeout time.Duration
	// CacheTTL is how long a mapping is reused (default 5m). A negative value
	// would cache a failure forever, so it is rejected.
	CacheTTL time.Duration
	// AllowInsecureHTTP permits a plain-HTTP service URL. Loopback is always
	// allowed: the platform's own sidecar is the common deployment.
	AllowInsecureHTTP bool
	// HTTPClient overrides the client (tests).
	HTTPClient *http.Client
	// Now overrides the clock (tests).
	Now func() time.Time
}

// FastDBDepartmentResolver resolves WeCom department ids into platform
// departments through the FastDB query API.
//
// It is the only place the platform learns a user's department: the JWT carries
// WeCom ids, and the platform's own department table lives in FastDB.
type FastDBDepartmentResolver struct {
	serviceURL  string
	accessToken string
	database    string
	mapping     contracts.DepartmentClaimMapping
	timeout     time.Duration
	cacheTTL    time.Duration
	client      *http.Client
	now         func() time.Time

	mu sync.Mutex
	// cache memoises id -> mapping (nil meaning "no platform department") until
	// it expires. A missing mapping is cached too: a token naming many unknown
	// departments must not become one query per request.
	cache map[int]departmentCacheEntry
}

type departmentCacheEntry struct {
	department *DepartmentMatch
	expiresAt  time.Time
}

// NewFastDBDepartmentResolver validates its options and builds a resolver.
//
// Misconfiguration is an error rather than a warning: a Gateway that cannot map
// departments would silently forward a user with no department, and the
// downstream MCP cannot tell that apart from a user who genuinely has none.
func NewFastDBDepartmentResolver(options FastDBDepartmentResolverOptions) (*FastDBDepartmentResolver, error) {
	serviceURL, err := validateDepartmentServiceURL(options.ServiceURL, options.AllowInsecureHTTP)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(options.AccessToken) == "" {
		return nil, errors.New("GATEWAY_FASTDB_ACCESS_TOKEN must not be empty")
	}
	if strings.TrimSpace(options.Database) == "" {
		return nil, errors.New("GATEWAY_FASTDB_DATABASE must not be empty")
	}
	if err := validateDepartmentMapping(options.Mapping); err != nil {
		return nil, err
	}
	timeout := options.Timeout
	if timeout == 0 {
		timeout = departmentDefaultTimeoutMS * time.Millisecond
	}
	if timeout < 0 {
		return nil, errors.New("GATEWAY_FASTDB_REQUEST_TIMEOUT_MS must be a positive integer")
	}
	cacheTTL := options.CacheTTL
	if cacheTTL == 0 {
		cacheTTL = departmentDefaultCacheTTLMS * time.Millisecond
	}
	if cacheTTL < 0 {
		return nil, errors.New("GATEWAY_DEPARTMENT_CACHE_TTL_MS must be a positive integer")
	}
	client := options.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: timeout, CheckRedirect: departmentRedirect}
	}
	now := options.Now
	if now == nil {
		now = time.Now
	}
	return &FastDBDepartmentResolver{
		serviceURL:  serviceURL,
		accessToken: options.AccessToken,
		database:    options.Database,
		mapping:     options.Mapping,
		timeout:     timeout,
		cacheTTL:    cacheTTL,
		client:      client,
		now:         now,
		cache:       map[int]departmentCacheEntry{},
	}, nil
}

// Resolve maps the user's WeCom department ids onto a platform department.
//
// The first id (in token order) that resolves to a department wins, and the
// mapping's OnNoMatch decides what happens when none does. Duplicates are
// ignored, and the field is removed rather than blanked when there is no match,
// so a downstream MCP sees "absent" rather than "empty".
func (r *FastDBDepartmentResolver) Resolve(ctx context.Context, user contracts.UserContext) (contracts.UserContext, error) {
	candidates := uniqueDepartmentIDs(user.WecomDepartmentIDs)
	if len(candidates) > departmentMaxIDs {
		return user, fmt.Errorf("JWT contains more than %d department ids", departmentMaxIDs)
	}

	resolved, err := r.resolveCandidates(ctx, candidates)
	if err != nil {
		return user, err
	}
	var matched *DepartmentMatch
	for _, id := range candidates {
		if department := resolved[id]; department != nil {
			matched = department
			break
		}
	}
	if matched == nil && r.mapping.OnNoMatch == "reject" {
		return user, errors.New("No platform department matches the JWT WeCom department ids")
	}

	next := user
	if matched == nil {
		next.DepartmentID = nil
		next.DepartmentName = ""
		return next, nil
	}
	departmentID := matched.DepartmentID
	next.DepartmentID = &departmentID
	next.DepartmentName = matched.DepartmentName
	return next, nil
}

// resolveCandidates answers every id, from the cache when possible.
func (r *FastDBDepartmentResolver) resolveCandidates(ctx context.Context, candidates []int) (map[int]*DepartmentMatch, error) {
	result := make(map[int]*DepartmentMatch, len(candidates))
	missing := make([]int, 0, len(candidates))
	now := r.now()

	r.mu.Lock()
	for _, id := range candidates {
		if entry, ok := r.cache[id]; ok && entry.expiresAt.After(now) {
			result[id] = entry.department
			continue
		}
		missing = append(missing, id)
	}
	r.mu.Unlock()

	if len(missing) == 0 {
		return result, nil
	}
	fetched, err := r.query(ctx, missing)
	if err != nil {
		return nil, err
	}

	expiresAt := now.Add(r.cacheTTL)
	r.mu.Lock()
	for _, id := range missing {
		department := fetched[id]
		// Bounded retention: a caller presenting many distinct valid ids must not
		// grow this map without limit. Expired entries are the first to go.
		if len(r.cache) >= departmentCacheMaxEntries {
			r.pruneLocked(now)
		}
		r.cache[id] = departmentCacheEntry{department: department, expiresAt: expiresAt}
		result[id] = department
	}
	r.mu.Unlock()
	return result, nil
}

// pruneLocked drops expired entries, and then any entries when everything is
// still valid: an unbounded cache is worse than losing a memoised mapping.
func (r *FastDBDepartmentResolver) pruneLocked(now time.Time) {
	for id, entry := range r.cache {
		if !entry.expiresAt.After(now) {
			delete(r.cache, id)
		}
	}
	if len(r.cache) < departmentCacheMaxEntries {
		return
	}
	// Still full: drop arbitrary entries until there is room. Map iteration order
	// is random, which is all this needs.
	for id := range r.cache {
		delete(r.cache, id)
		if len(r.cache) < departmentCacheMaxEntries {
			return
		}
	}
}
