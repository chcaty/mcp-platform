package identity

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

// departmentHarness serves the FastDB /v1/query shape and counts the calls.
type departmentHarness struct {
	server *httptest.Server
	calls  atomic.Int64
	// rows is what the next query answers; body overrides the whole response.
	rows [][]any
	body string
	// status overrides the response status.
	status int
}

func newDepartmentHarness(t *testing.T) *departmentHarness {
	t.Helper()
	harness := &departmentHarness{rows: [][]any{}}
	harness.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		harness.calls.Add(1)
		if r.URL.Path != "/v1/query" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if got := r.Header.Get("authorization"); got != "Bearer test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if harness.status != 0 {
			w.WriteHeader(harness.status)
			return
		}
		w.Header().Set("content-type", "application/json")
		if harness.body != "" {
			_, _ = w.Write([]byte(harness.body))
			return
		}
		payload := map[string]any{
			"columns": []map[string]any{{"name": "dept_id"}, {"name": "dept_name"}, {"name": "wecom_department_id"}},
			"rows":    harness.rows,
		}
		_ = json.NewEncoder(w).Encode(payload)
	}))
	t.Cleanup(harness.server.Close)
	return harness
}

func departmentResolverForTest(t *testing.T, harness *departmentHarness, mapping contracts.DepartmentClaimMapping) *FastDBDepartmentResolver {
	t.Helper()
	resolver, err := NewFastDBDepartmentResolver(FastDBDepartmentResolverOptions{
		ServiceURL:  harness.server.URL,
		AccessToken: "test-token",
		Database:    "platform",
		Mapping:     mapping,
		// A short TTL keeps the cache tests honest.
		CacheTTL: 30 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewFastDBDepartmentResolver: %v", err)
	}
	return resolver
}

func TestDepartmentResolverMapsTheFirstMatchingID(t *testing.T) {
	t.Parallel()
	harness := newDepartmentHarness(t)
	harness.rows = [][]any{{float64(7), "Platform", float64(100)}}
	resolver := departmentResolverForTest(t, harness, contracts.DepartmentClaimMapping{Source: "wecom_department_ids", OnNoMatch: "omit"})

	user, err := resolver.Resolve(context.Background(), contracts.UserContext{
		Subject: "alice", WecomDepartmentIDs: []int{999, 100, 100},
	})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if user.DepartmentID == nil || *user.DepartmentID != 7 || user.DepartmentName != "Platform" {
		t.Fatalf("department = %v / %q, want 7 / Platform", user.DepartmentID, user.DepartmentName)
	}
	// The duplicate must not become a second bound parameter.
	if harness.calls.Load() != 1 {
		t.Fatalf("queries = %d, want one", harness.calls.Load())
	}
}

func TestDepartmentResolverRejectsInvalidResponseBeforeCaching(t *testing.T) {
	const valid = `{"columns":[{"name":"dept_id"},{"name":"dept_name"},{"name":"wecom_department_id"}],"rows":[[7,"Platform",100]]}`
	for name, suffix := range map[string]string{
		"trailing document": "{}",
		"oversized":         strings.Repeat(" ", maxIdentityResponseBytes),
	} {
		t.Run(name, func(t *testing.T) {
			harness := newDepartmentHarness(t)
			harness.body = valid + suffix
			resolver := departmentResolverForTest(t, harness, contracts.DepartmentClaimMapping{Source: "wecom_department_ids"})
			user := contracts.UserContext{WecomDepartmentIDs: []int{100}}
			if _, err := resolver.Resolve(t.Context(), user); err == nil {
				t.Fatal("accepted invalid department response")
			}
			harness.body = valid
			got, err := resolver.Resolve(t.Context(), user)
			if err != nil || got.DepartmentID == nil || *got.DepartmentID != 7 || harness.calls.Load() != 2 {
				t.Fatalf("retry returned department %v, err %v, requests %d", got.DepartmentID, err, harness.calls.Load())
			}
		})
	}
}

func TestDepartmentResolverOmitsOrRejectsAnUnmatchedID(t *testing.T) {
	t.Parallel()
	harness := newDepartmentHarness(t)
	harness.rows = [][]any{}

	omit := departmentResolverForTest(t, harness, contracts.DepartmentClaimMapping{Source: "wecom_department_ids", OnNoMatch: "omit"})
	user, err := omit.Resolve(context.Background(), contracts.UserContext{Subject: "alice", WecomDepartmentIDs: []int{42}})
	if err != nil {
		t.Fatalf("Resolve(omit): %v", err)
	}
	// Absent rather than blank: a downstream MCP must be able to tell "no
	// department" apart from "department with an empty name".
	if user.DepartmentID != nil || user.DepartmentName != "" {
		t.Fatalf("department = %v / %q, want it removed", user.DepartmentID, user.DepartmentName)
	}

	reject := departmentResolverForTest(t, harness, contracts.DepartmentClaimMapping{Source: "wecom_department_ids", OnNoMatch: "reject"})
	if _, err := reject.Resolve(context.Background(), contracts.UserContext{Subject: "alice", WecomDepartmentIDs: []int{42}}); err == nil {
		t.Fatal("onNoMatch=reject must fail the request")
	}
}

func TestDepartmentResolverCachesIncludingMisses(t *testing.T) {
	t.Parallel()
	harness := newDepartmentHarness(t)
	harness.rows = [][]any{{float64(7), "Platform", float64(100)}}
	resolver := departmentResolverForTest(t, harness, contracts.DepartmentClaimMapping{Source: "wecom_department_ids"})

	user := contracts.UserContext{Subject: "alice", WecomDepartmentIDs: []int{100, 555}}
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := resolver.Resolve(context.Background(), user); err != nil {
			t.Fatalf("Resolve: %v", err)
		}
	}
	// One query covers both ids; the misses are cached too, so a token naming
	// many unknown departments cannot become one query per request.
	if harness.calls.Load() != 1 {
		t.Fatalf("queries = %d, want one (the cache must memoise misses too)", harness.calls.Load())
	}

	time.Sleep(60 * time.Millisecond)
	if _, err := resolver.Resolve(context.Background(), user); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if harness.calls.Load() != 2 {
		t.Fatalf("queries = %d, want a refresh after the TTL", harness.calls.Load())
	}
}

func TestDepartmentResolverRejectsOversizedAndInvalidPayloads(t *testing.T) {
	t.Parallel()
	harness := newDepartmentHarness(t)
	resolver := departmentResolverForTest(t, harness, contracts.DepartmentClaimMapping{Source: "wecom_department_ids"})

	// More ids than the bound: refused before any query is made.
	many := make([]int, departmentMaxIDs+1)
	for index := range many {
		many[index] = index
	}
	if _, err := resolver.Resolve(context.Background(), contracts.UserContext{WecomDepartmentIDs: many}); err == nil {
		t.Fatal("an oversized department list must be refused")
	}
	if harness.calls.Load() != 0 {
		t.Fatal("an oversized list must be refused before the query")
	}

	// A short row must not be mistaken for a valid mapping.
	harness.rows = [][]any{{float64(7)}}
	if _, err := resolver.Resolve(context.Background(), contracts.UserContext{WecomDepartmentIDs: []int{100}}); err == nil {
		t.Fatal("a short row must be refused")
	}

	// A negative id is not a usable department.
	harness.rows = [][]any{{float64(-7), "Platform", float64(100)}}
	if _, err := resolver.Resolve(context.Background(), contracts.UserContext{WecomDepartmentIDs: []int{100}}); err == nil {
		t.Fatal("a negative dept_id must be refused")
	}

	// A blank name is refused rather than injected as an empty department name.
	harness.rows = [][]any{{float64(7), "   ", float64(100)}}
	if _, err := resolver.Resolve(context.Background(), contracts.UserContext{WecomDepartmentIDs: []int{100}}); err == nil {
		t.Fatal("a blank dept_name must be refused")
	}

	harness.rows = nil
	harness.status = http.StatusInternalServerError
	if _, err := resolver.Resolve(context.Background(), contracts.UserContext{WecomDepartmentIDs: []int{101}}); err == nil ||
		!strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("error = %v, want the HTTP status reported", err)
	}
}

func TestDepartmentResolverConfigurationIsAllOrNothing(t *testing.T) {
	t.Parallel()
	mapping := contracts.ClaimMapping{Department: &contracts.DepartmentClaimMapping{Source: "wecom_department_ids"}}

	// Nothing configured: no resolver, and no error.
	resolver, err := FastDBDepartmentResolverFromEnv(FastDBDepartmentOptions{}, mapping, nil)
	if err != nil || resolver != nil {
		t.Fatalf("resolver = %v, err = %v; want nil resolver and no error", resolver, err)
	}
	// A partial set is a startup failure, not a silently disabled feature.
	if _, err := FastDBDepartmentResolverFromEnv(FastDBDepartmentOptions{
		ServiceURL: "https://fastdb.internal", AccessToken: "token",
	}, mapping, nil); err == nil {
		t.Fatal("a partial FastDB configuration must be refused")
	}
	// Configured without the claim mapping the resolver needs.
	if _, err := FastDBDepartmentResolverFromEnv(FastDBDepartmentOptions{
		ServiceURL: "https://fastdb.internal", AccessToken: "token", Database: "platform",
	}, contracts.ClaimMapping{}, nil); err == nil {
		t.Fatal("a missing claimMapping.department must be refused")
	}
	// Plain HTTP off-box would leak the token.
	if _, err := FastDBDepartmentResolverFromEnv(FastDBDepartmentOptions{
		ServiceURL: "http://fastdb.internal", AccessToken: "token", Database: "platform",
	}, mapping, nil); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("err = %v, want the HTTPS requirement", err)
	}
	// Loopback HTTP is the platform's own sidecar deployment.
	if _, err := FastDBDepartmentResolverFromEnv(FastDBDepartmentOptions{
		ServiceURL: "http://127.0.0.1:9000/", AccessToken: "token", Database: "platform",
	}, mapping, nil); err != nil {
		t.Fatalf("loopback HTTP must be allowed: %v", err)
	}
	// A non-numeric timeout is refused rather than defaulted.
	if _, err := FastDBDepartmentResolverFromEnv(FastDBDepartmentOptions{
		ServiceURL: "https://fastdb.internal", AccessToken: "token", Database: "platform",
		RequestTimeoutMS: "10s",
	}, mapping, nil); err == nil {
		t.Fatal("a malformed timeout must be refused")
	}
}

// unsignedJWT builds a compact JWS whose payload carries the given claims. The
// trusted-gateway mode decodes without verifying, which is exactly the shape the
// Manager signs and the Gateway trusts on an intranet.
func unsignedJWT(t *testing.T, claims map[string]any) string {
	t.Helper()
	encode := func(value any) string {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("marshal segment: %v", err)
		}
		return base64.RawURLEncoding.EncodeToString(data)
	}
	return encode(map[string]any{"alg": "none"}) + "." + encode(claims) + "." + encode("signature")
}

func TestAuthenticatorAppliesTheDepartmentResolver(t *testing.T) {
	t.Parallel()
	harness := newDepartmentHarness(t)
	harness.rows = [][]any{{float64(7), "Platform", float64(100)}}
	resolver := departmentResolverForTest(t, harness, contracts.DepartmentClaimMapping{Source: "wecom_department_ids"})

	authenticator, err := New(Options{
		Mode:        ModeTrustedGateway,
		Departments: resolver,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	result, err := authenticator.Authenticate(context.Background(), "", unsignedJWT(t, map[string]any{
		"sub":                  "alice",
		"iss":                  "https://platform.test",
		"wecom_department_ids": []any{float64(100)},
	}))
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if result.User.DepartmentID == nil || *result.User.DepartmentID != 7 {
		t.Fatalf("department = %v, want the resolved one", result.User.DepartmentID)
	}

	// mode "none" impersonates a fixed intranet identity and never resolves.
	noneMode, err := New(Options{Mode: ModeNone, Departments: resolver})
	if err != nil {
		t.Fatalf("New(none): %v", err)
	}
	before := harness.calls.Load()
	intranet, err := noneMode.Authenticate(context.Background(), "", unsignedJWT(t, map[string]any{
		"sub":                  "alice",
		"iss":                  "https://platform.test",
		"wecom_department_ids": []any{float64(100)},
	}))
	if err != nil {
		t.Fatalf("Authenticate(none): %v", err)
	}
	if intranet.User.DepartmentID != nil {
		t.Error("mode none must not consult the department resolver")
	}
	if harness.calls.Load() != before {
		t.Error("mode none issued a department query")
	}
}
