package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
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
		client = &http.Client{Timeout: timeout}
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

// departmentQueryRequest is the FastDB /v1/query body.
type departmentQueryRequest struct {
	Database string         `json:"database"`
	SQL      string         `json:"sql"`
	Params   map[string]any `json:"params"`
}

// departmentQueryResponse is the FastDB result shape.
type departmentQueryResponse struct {
	Columns []struct {
		Name string `json:"name"`
	} `json:"columns"`
	Rows [][]any `json:"rows"`
}

// query reads the mappings of the given WeCom department ids.
func (r *FastDBDepartmentResolver) query(ctx context.Context, wecomIDs []int) (map[int]*DepartmentMatch, error) {
	if len(wecomIDs) == 0 {
		return map[int]*DepartmentMatch{}, nil
	}
	params := make(map[string]any, len(wecomIDs))
	placeholders := make([]string, 0, len(wecomIDs))
	for index, id := range wecomIDs {
		name := "wecom_" + strconv.Itoa(index)
		params[name] = id
		placeholders = append(placeholders, ":"+name)
	}
	body, err := json.Marshal(departmentQueryRequest{
		Database: r.database,
		SQL: "SELECT dept_id, dept_name, wecom_department_id FROM public.department " +
			"WHERE wecom_department_id IN (" + strings.Join(placeholders, ", ") + ") ORDER BY dept_id ASC",
		Params: params,
	})
	if err != nil {
		return nil, err
	}

	queryCtx := ctx
	if r.timeout > 0 {
		var cancel context.CancelFunc
		queryCtx, cancel = context.WithTimeout(ctx, r.timeout)
		defer cancel()
	}
	request, err := http.NewRequestWithContext(queryCtx, http.MethodPost, r.serviceURL+"/v1/query", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("authorization", "Bearer "+r.accessToken)
	request.Header.Set("content-type", "application/json")
	request.Header.Set("accept", "application/json")

	response, err := r.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("department mapping service is unreachable: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
	}()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("Department mapping service returned HTTP %d", response.StatusCode)
	}
	var payload departmentQueryResponse
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("FastDB department query returned an invalid result shape: %w", err)
	}

	index := map[string]int{}
	for position, column := range payload.Columns {
		index[column.Name] = position
	}
	deptIndex, hasDept := index["dept_id"]
	nameIndex, hasName := index["dept_name"]
	wecomIndex, hasWecom := index["wecom_department_id"]
	if payload.Rows == nil || !hasDept || !hasName || !hasWecom {
		return nil, errors.New("FastDB department query returned an invalid result shape")
	}

	result := make(map[int]*DepartmentMatch, len(payload.Rows))
	for _, row := range payload.Rows {
		wecomID, err := departmentInteger(cell(row, wecomIndex), "wecom_department_id")
		if err != nil {
			return nil, err
		}
		departmentID, err := departmentInteger(cell(row, deptIndex), "dept_id")
		if err != nil {
			return nil, err
		}
		rawName, ok := cell(row, nameIndex).(string)
		if !ok || strings.TrimSpace(rawName) == "" {
			return nil, errors.New("FastDB returned an invalid dept_name")
		}
		// The query orders by dept_id, so the first row wins when several rows
		// share a WeCom id, exactly like the TypeScript resolver.
		if _, seen := result[wecomID]; !seen {
			result[wecomID] = &DepartmentMatch{DepartmentID: departmentID, DepartmentName: strings.TrimSpace(rawName)}
		}
	}
	return result, nil
}

// cell reads one column out of a row, returning nil when the row is short.
func cell(row []any, index int) any {
	if index < 0 || index >= len(row) {
		return nil
	}
	return row[index]
}

// departmentInteger accepts the JSON numbers FastDB returns, refusing anything
// that is not a non-negative integer. A negative or fractional id would be
// silently unusable downstream.
func departmentInteger(value any, label string) (int, error) {
	number, ok := value.(float64)
	if !ok {
		if parsed, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(value))); err == nil {
			number = float64(parsed)
		} else {
			return 0, fmt.Errorf("FastDB returned an invalid %s", label)
		}
	}
	if number < 0 || number != float64(int64(number)) {
		return 0, fmt.Errorf("FastDB returned an invalid %s", label)
	}
	return int(number), nil
}

// uniqueDepartmentIDs drops duplicates while preserving token order: the first
// listed department is the one that wins a match.
func uniqueDepartmentIDs(ids []int) []int {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[int]bool, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// validateDepartmentMapping requires the mapping a resolver needs. The Gateway
// authenticates before its first route snapshot arrives, so a missing department
// mapping has to be caught at construction rather than at the first request.
func validateDepartmentMapping(mapping contracts.DepartmentClaimMapping) error {
	if strings.TrimSpace(mapping.Source) == "" {
		return errors.New("claimMapping.department is required when Gateway FastDB department mapping is enabled")
	}
	return nil
}

// validateDepartmentServiceURL requires HTTPS, or HTTP on loopback, or HTTP with
// the explicit insecure opt-in: the access token travels in a header, so a plain
// HTTP endpoint off-box would leak it on the network.
func validateDepartmentServiceURL(raw string, allowInsecureHTTP bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("GATEWAY_FASTDB_SERVICE_URL must not be empty")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("GATEWAY_FASTDB_SERVICE_URL is not a URL: %w", err)
	}
	loopback := parsed.Hostname() == "localhost" || parsed.Hostname() == "127.0.0.1" ||
		parsed.Hostname() == "::1" || parsed.Hostname() == "[::1]"
	switch {
	case parsed.Scheme == "https":
	case parsed.Scheme == "http" && (loopback || allowInsecureHTTP):
	default:
		return "", errors.New("GATEWAY_FASTDB_SERVICE_URL must use HTTPS (HTTP is allowed only for loopback or when explicitly enabled)")
	}
	if parsed.Host == "" {
		return "", errors.New("GATEWAY_FASTDB_SERVICE_URL must include a host")
	}
	return strings.TrimSuffix(parsed.String(), "/"), nil
}

// FastDBDepartmentOptions carries the environment values the resolver needs.
type FastDBDepartmentOptions struct {
	ServiceURL        string
	AccessToken       string
	Database          string
	RequestTimeoutMS  string
	CacheTTLMS        string
	AllowInsecureHTTP string
}

// FastDBDepartmentResolverFromEnv builds the resolver a Gateway needs, or nil
// when no FastDB value is configured.
//
// Configuration is all-or-nothing: a partial set is an error, because a Gateway
// that half-resolves departments would forward users with no department and no
// way to tell why.
func FastDBDepartmentResolverFromEnv(options FastDBDepartmentOptions, mapping contracts.ClaimMapping, client *http.Client) (*FastDBDepartmentResolver, error) {
	values := []string{options.ServiceURL, options.AccessToken, options.Database}
	configured := 0
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			configured++
		}
	}
	if configured == 0 {
		return nil, nil
	}
	if configured != len(values) {
		return nil, errors.New("GATEWAY_FASTDB_SERVICE_URL, GATEWAY_FASTDB_ACCESS_TOKEN and GATEWAY_FASTDB_DATABASE must be configured together")
	}
	if mapping.Department == nil {
		return nil, errors.New("claimMapping.department is required when Gateway FastDB department mapping is enabled")
	}
	timeout, err := departmentDuration(options.RequestTimeoutMS, departmentDefaultTimeoutMS, "GATEWAY_FASTDB_REQUEST_TIMEOUT_MS")
	if err != nil {
		return nil, err
	}
	cacheTTL, err := departmentDuration(options.CacheTTLMS, departmentDefaultCacheTTLMS, "GATEWAY_DEPARTMENT_CACHE_TTL_MS")
	if err != nil {
		return nil, err
	}
	return NewFastDBDepartmentResolver(FastDBDepartmentResolverOptions{
		ServiceURL:        options.ServiceURL,
		AccessToken:       options.AccessToken,
		Database:          options.Database,
		Mapping:           *mapping.Department,
		Timeout:           timeout,
		CacheTTL:          cacheTTL,
		AllowInsecureHTTP: strings.EqualFold(strings.TrimSpace(options.AllowInsecureHTTP), "true"),
		HTTPClient:        client,
	})
}

// departmentDuration parses a millisecond environment value, rejecting anything
// that is not a positive integer rather than falling back to the default: a typo
// would otherwise silently change the timeout.
func departmentDuration(raw string, fallbackMS int, label string) (time.Duration, error) {
	if strings.TrimSpace(raw) == "" {
		return time.Duration(fallbackMS) * time.Millisecond, nil
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", label)
	}
	return time.Duration(parsed) * time.Millisecond, nil
}
