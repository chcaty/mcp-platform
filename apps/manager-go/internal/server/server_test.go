package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/bootstrap"
	"github.com/mcp-platform/manager/internal/control"
	"github.com/mcp-platform/manager/internal/platform"
)

// Test credentials. None of them is a real secret; they exist so the routing and
// admission checks can be exercised without a database, a runtime or a network.
const (
	testControlToken  = "test-control-token"
	testInternalToken = "test-internal-token"
	testConsoleToken  = "test-console-token"
)

// sha256HexDigest is a syntactically valid learned-resource lookup key.
const sha256HexDigest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// --- Stubs ---------------------------------------------------------------

// stubSnapshotSource is an in-memory gateway snapshot store.
type stubSnapshotSource struct {
	current *contracts.GatewaySnapshot
	changed chan struct{}
}

func (s *stubSnapshotSource) Current() *contracts.GatewaySnapshot { return s.current }

func (s *stubSnapshotSource) SnapshotAndWatch() (*contracts.GatewaySnapshot, <-chan struct{}) {
	return s.current, s.changed
}

// stubLearnedResources records pushes and answers lookups from a map.
type stubLearnedResources struct {
	remembered []contracts.LearnedResourceEntry
	owners     map[string][]string
}

func (s *stubLearnedResources) Remember(_ context.Context, entries []contracts.LearnedResourceEntry) error {
	s.remembered = append(s.remembered, entries...)
	return nil
}

func (s *stubLearnedResources) Owners(_ context.Context, key string) ([]string, error) {
	return s.owners[key], nil
}

// stubAPI is a stand-in for the control API: it answers everything it receives
// and records the paths it was asked for.
type stubAPI struct {
	paths []string
}

func (a *stubAPI) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.paths = append(a.paths, r.URL.Path)
		if r.URL.Path == "/health" {
			platform.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
			return
		}
		platform.WriteJSON(w, http.StatusOK, map[string]any{"path": r.URL.Path})
	})
}

// --- Harness -------------------------------------------------------------

// testConfig is a fully populated configuration for the routing tests.
func testConfig() *bootstrap.Config {
	return &bootstrap.Config{
		Port:                 testPort,
		ManagerHost:          "127.0.0.1",
		BaseURL:              "http://127.0.0.1:8080",
		ControlToken:         testControlToken,
		InternalServiceToken: testInternalToken,
		ConsoleAccessToken:   testConsoleToken,
		DataDir:              "data",
	}
}

// testPort is an arbitrary, never-bound port.
const testPort = 18080

// newTestServer builds a server over stubs. The control plane is real but empty:
// it has no configuration store, so the internal registration endpoint answers
// 503 after its authorization check.
func newTestServer(t *testing.T, mutate func(*Options)) (*Server, *stubAPI, *stubLearnedResources, *stubSnapshotSource) {
	t.Helper()

	api := &stubAPI{}
	learned := &stubLearnedResources{owners: map[string][]string{}}
	gateway := &stubSnapshotSource{changed: make(chan struct{}, 1)}

	options := Options{
		Config:  testConfig(),
		Plane:   control.NewControlPlane(control.PlaneOptions{}),
		API:     api,
		Gateway: gateway,
		Learned: learned,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		RuntimeControl: control.NewRuntimeControlServer(control.RuntimeControlOptions{
			Token: testInternalToken,
		}),
	}
	if mutate != nil {
		mutate(&options)
	}
	return New(options), api, learned, gateway
}

// do issues one request against the routed handler.
func do(t *testing.T, server *Server, method, target string, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, target, reader)
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)
	return recorder
}

// bearer is the Authorization header of a Bearer credential.
func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

// --- Health and API delegation -------------------------------------------

func TestHealthDelegatesToControlAPI(t *testing.T) {
	server, api, _, _ := newTestServer(t, nil)

	response := do(t, server, http.MethodGet, "/health", "", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if body := strings.TrimSpace(response.Body.String()); body != `{"status":"ok"}` {
		t.Fatalf("body = %q, want the control API's health payload", body)
	}
	if len(api.paths) != 1 || api.paths[0] != "/health" {
		t.Fatalf("control API paths = %v, want [/health]", api.paths)
	}
}

func TestAPIDelegationWithConsoleToken(t *testing.T) {
	server, api, _, _ := newTestServer(t, nil)

	response := do(t, server, http.MethodGet, "/api/servers", "", map[string]string{consoleTokenHeader: testConsoleToken})
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if len(api.paths) != 1 || api.paths[0] != "/api/servers" {
		t.Fatalf("control API paths = %v, want [/api/servers]", api.paths)
	}
}

func TestAPIRejectedWithoutConsoleToken(t *testing.T) {
	server, api, _, _ := newTestServer(t, nil)

	response := do(t, server, http.MethodGet, "/api/servers", "", nil)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", response.Code)
	}
	if len(api.paths) != 0 {
		t.Fatalf("control API must not be reached without the console token, got %v", api.paths)
	}
}

func TestAPIRejectedWithWrongConsoleToken(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	response := do(t, server, http.MethodGet, "/api/servers", "", map[string]string{consoleTokenHeader: "wrong"})
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", response.Code)
	}
}

func TestAPIUngatedWhenNoConsoleTokenConfigured(t *testing.T) {
	server, api, _, _ := newTestServer(t, func(options *Options) {
		options.Config.ConsoleAccessToken = ""
	})

	response := do(t, server, http.MethodGet, "/api/servers", "", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if len(api.paths) != 1 {
		t.Fatalf("control API paths = %v, want one delegation", api.paths)
	}
}

func TestAPIAbsentAnswers503(t *testing.T) {
	server, _, _, _ := newTestServer(t, func(options *Options) { options.API = nil })

	response := do(t, server, http.MethodGet, "/api/servers", "", map[string]string{consoleTokenHeader: testConsoleToken})
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
}

// --- Console and 404 -----------------------------------------------------

func TestConsoleServesEmbeddedShell(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	for _, target := range []string{"/", "/settings/servers"} {
		response := do(t, server, http.MethodGet, target, "", nil)
		if response.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", target, response.Code)
		}
		if contentType := response.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "text/html") {
			t.Fatalf("GET %s content type = %q, want text/html", target, contentType)
		}
	}
}

func TestUnknownAssetIs404(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	response := do(t, server, http.MethodGet, "/assets/missing.js", "", nil)
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", response.Code)
	}
	if body := strings.TrimSpace(response.Body.String()); body != `{"error":"Not found"}` {
		t.Fatalf("body = %q, want the JSON 404", body)
	}
}

func TestNonGetUnroutedIs404(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	response := do(t, server, http.MethodPost, "/nothing-here", "", nil)
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", response.Code)
	}
}

func TestUnknownInternalPathIs404(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	response := do(t, server, http.MethodGet, "/internal/unknown", "", bearer(testControlToken))
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", response.Code)
	}
}

// --- Snapshot endpoints --------------------------------------------------

func TestSnapshotPollAuthorization(t *testing.T) {
	server, _, _, gateway := newTestServer(t, nil)
	gateway.current = &contracts.GatewaySnapshot{Revision: 5}

	cases := []struct {
		name    string
		headers map[string]string
		status  int
	}{
		{"no credential", nil, http.StatusUnauthorized},
		{"wrong credential", bearer("nope"), http.StatusUnauthorized},
		{"bearer", bearer(testControlToken), http.StatusOK},
		{"platform token header", map[string]string{"X-MCP-Platform-Token": testControlToken}, http.StatusOK},
		{"console token is not a control credential", map[string]string{consoleTokenHeader: testConsoleToken}, http.StatusUnauthorized},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			response := do(t, server, http.MethodGet, "/internal/snapshot?since=0", "", testCase.headers)
			if response.Code != testCase.status {
				t.Fatalf("status = %d, want %d", response.Code, testCase.status)
			}
		})
	}
}

func TestSnapshotPollReturnsSnapshotAndNotModified(t *testing.T) {
	server, _, _, gateway := newTestServer(t, nil)
	gateway.current = &contracts.GatewaySnapshot{Revision: 5, ChecksumSHA256: "abc"}

	response := do(t, server, http.MethodGet, "/internal/snapshot?since=0", "", bearer(testControlToken))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	var snapshot contracts.GatewaySnapshot
	if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if snapshot.Revision != 5 || snapshot.ChecksumSHA256 != "abc" {
		t.Fatalf("snapshot = %+v, want revision 5 and checksum abc", snapshot)
	}

	upToDate := do(t, server, http.MethodGet, "/internal/snapshot?since=5", "", bearer(testControlToken))
	if upToDate.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304", upToDate.Code)
	}
}

func TestSnapshotPollWithoutStoreAnswers503(t *testing.T) {
	server, _, _, _ := newTestServer(t, func(options *Options) { options.Gateway = nil })

	response := do(t, server, http.MethodGet, "/internal/snapshot", "", bearer(testControlToken))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
}

func TestSnapshotStreamRequiresControlToken(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	response := do(t, server, http.MethodGet, "/internal/snapshot/stream", "", nil)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", response.Code)
	}
}

func TestSnapshotStreamEmitsSnapshot(t *testing.T) {
	server, _, _, gateway := newTestServer(t, nil)
	gateway.current = &contracts.GatewaySnapshot{Revision: 3}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request := httptest.NewRequest(http.MethodGet, "/internal/snapshot/stream?since=0", nil).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer "+testControlToken)

	// The recorder signals the first write, so the test never reads the body
	// while the handler goroutine is still writing to it.
	recorder := newSignalingRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.Handler().ServeHTTP(recorder, request)
	}()

	select {
	case <-recorder.firstWrite:
	case <-time.After(2 * time.Second):
		cancel()
		<-done
		t.Fatal("the snapshot stream did not emit anything")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the snapshot stream did not stop after its context was cancelled")
	}

	if contentType := recorder.Header().Get("Content-Type"); contentType != "text/event-stream" {
		t.Fatalf("content type = %q, want text/event-stream", contentType)
	}
	if body := recorder.Body.String(); !strings.Contains(body, `"revision":3`) {
		t.Fatalf("stream body = %q, want the revision-3 snapshot", body)
	}
}

// signalingRecorder is a response recorder that closes firstWrite on its first
// write, which lets a test wait for a streaming handler without racing it.
type signalingRecorder struct {
	*httptest.ResponseRecorder
	firstWrite chan struct{}
	once       sync.Once
}

func newSignalingRecorder() *signalingRecorder {
	return &signalingRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		firstWrite:       make(chan struct{}),
	}
}

func (r *signalingRecorder) Write(data []byte) (int, error) {
	written, err := r.ResponseRecorder.Write(data)
	r.once.Do(func() { close(r.firstWrite) })
	return written, err
}

func TestControlStatusReportsRevision(t *testing.T) {
	server, _, _, gateway := newTestServer(t, nil)
	gateway.current = &contracts.GatewaySnapshot{Revision: 7}

	response := do(t, server, http.MethodGet, "/internal/control-status", "", bearer(testControlToken))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if body := strings.TrimSpace(response.Body.String()); body != `{"revision":7}` {
		t.Fatalf("body = %q, want revision 7", body)
	}

	unauthorized := do(t, server, http.MethodGet, "/internal/control-status", "", nil)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", unauthorized.Code)
	}
}

// --- Learned resources ---------------------------------------------------

func TestLearnedResourcesRequireControlToken(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	response := do(t, server, http.MethodGet, "/internal/learned-resources?key="+sha256HexDigest, "", nil)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", response.Code)
	}
}

func TestLearnedResourcesWithoutStoreAnswers503(t *testing.T) {
	server, _, _, _ := newTestServer(t, func(options *Options) { options.Learned = nil })

	response := do(t, server, http.MethodGet, "/internal/learned-resources?key="+sha256HexDigest, "", bearer(testControlToken))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
}

func TestLearnedResourceLookup(t *testing.T) {
	server, _, learned, _ := newTestServer(t, nil)
	learned.owners[sha256HexDigest] = []string{"server-b", "server-a"}

	response := do(t, server, http.MethodGet, "/internal/learned-resources?key="+sha256HexDigest, "", bearer(testControlToken))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	var lookup contracts.LearnedResourceLookup
	if err := json.Unmarshal(response.Body.Bytes(), &lookup); err != nil {
		t.Fatalf("decode lookup: %v", err)
	}
	if len(lookup.ServerIDs) != 2 {
		t.Fatalf("server ids = %v, want two owners", lookup.ServerIDs)
	}

	empty := do(t, server, http.MethodGet, "/internal/learned-resources?key="+strings.Repeat("f", 64), "", bearer(testControlToken))
	if body := strings.TrimSpace(empty.Body.String()); body != `{"serverIds":[]}` {
		t.Fatalf("empty lookup body = %q, want an empty array", body)
	}
}

func TestLearnedResourceLookupRejectsBadKey(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	for _, target := range []string{"/internal/learned-resources", "/internal/learned-resources?key=not-a-digest"} {
		response := do(t, server, http.MethodGet, target, "", bearer(testControlToken))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("GET %s status = %d, want 400", target, response.Code)
		}
	}
}

func TestLearnedResourcePush(t *testing.T) {
	server, _, learned, _ := newTestServer(t, nil)

	body := `{"entries":[{"key":"` + sha256HexDigest + `","serverId":"srv-1","ttlMs":1000}]}`
	response := do(t, server, http.MethodPost, "/internal/learned-resources", body, bearer(testControlToken))
	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", response.Code)
	}
	if len(learned.remembered) != 1 || learned.remembered[0].ServerID != "srv-1" {
		t.Fatalf("remembered = %+v, want one entry for srv-1", learned.remembered)
	}
}

func TestLearnedResourcePushRejectsInvalidPayload(t *testing.T) {
	server, _, learned, _ := newTestServer(t, nil)

	invalid := []string{
		`{}`,
		`{"entries":{}}`,
		`{"entries":[{"serverId":"srv-1"}]}`,
		`{"entries":[{"key":"` + sha256HexDigest + `"}]}`,
		`not json`,
	}
	for _, body := range invalid {
		response := do(t, server, http.MethodPost, "/internal/learned-resources", body, bearer(testControlToken))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("POST %s status = %d, want 400", body, response.Code)
		}
	}
	if len(learned.remembered) != 0 {
		t.Fatalf("no entry must be remembered, got %+v", learned.remembered)
	}
}

func TestLearnedResourcesRejectOtherMethods(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	response := do(t, server, http.MethodPatch, "/internal/learned-resources", "", bearer(testControlToken))
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", response.Code)
	}
	if allow := response.Header().Get("Allow"); allow != "GET, POST" {
		t.Fatalf("Allow = %q, want \"GET, POST\"", allow)
	}
}

// --- Internal service registration ---------------------------------------

func TestInternalRegistryRequiresInternalServiceToken(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)
	body := `{"url":"http://10.0.0.2:8001/mcp"}`

	noCredential := do(t, server, http.MethodPut, "/internal/registry/servers/demo", body, nil)
	if noCredential.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", noCredential.Code)
	}

	// The control token is not the registration credential.
	controlCredential := do(t, server, http.MethodPut, "/internal/registry/servers/demo", body, bearer(testControlToken))
	if controlCredential.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 for the control token", controlCredential.Code)
	}
}

func TestInternalRegistryUnconfiguredWithoutToken(t *testing.T) {
	server, _, _, _ := newTestServer(t, func(options *Options) {
		options.Config.InternalServiceToken = ""
	})

	response := do(t, server, http.MethodPut, "/internal/registry/servers/demo", `{"url":"http://x/mcp"}`, nil)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
}

func TestInternalRegistryValidatesServerID(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	response := do(t, server, http.MethodPut, "/internal/registry/servers/bad%20id", `{"url":"http://x/mcp"}`, bearer(testInternalToken))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.Code)
	}
}

func TestInternalRegistryValidatesURL(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	for _, body := range []string{`{"url":"ftp://x/mcp"}`, `{"url":""}`, `not json`} {
		response := do(t, server, http.MethodPut, "/internal/registry/servers/demo", body, bearer(testInternalToken))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("PUT %s status = %d, want 400", body, response.Code)
		}
	}
}

func TestInternalRegistryWithoutConfigStoreAnswers503(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	// The plane carries no configuration store (no database in this test), so
	// the endpoint is authorized but unusable.
	put := do(t, server, http.MethodPut, "/internal/registry/servers/demo", `{"url":"http://x/mcp"}`, bearer(testInternalToken))
	if put.Code != http.StatusServiceUnavailable {
		t.Fatalf("PUT status = %d, want 503", put.Code)
	}
	deleteResponse := do(t, server, http.MethodDelete, "/internal/registry/servers/demo", "", bearer(testInternalToken))
	if deleteResponse.Code != http.StatusServiceUnavailable {
		t.Fatalf("DELETE status = %d, want 503", deleteResponse.Code)
	}
}

func TestInternalRegistryRejectsOtherMethods(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	response := do(t, server, http.MethodGet, "/internal/registry/servers/demo", "", bearer(testInternalToken))
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", response.Code)
	}
	if allow := response.Header().Get("Allow"); allow != "PUT, DELETE" {
		t.Fatalf("Allow = %q, want \"PUT, DELETE\"", allow)
	}
}

// --- Runtime control mount -----------------------------------------------

func TestRuntimeControlIsMountedAndAuthenticated(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	// The real Runtime Control handler authenticates before anything else.
	unauthorized := do(t, server, http.MethodPost, "/internal/runtime-control/status", `{}`, nil)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", unauthorized.Code)
	}

	// With the internal token it reaches the handler, which reports the missing
	// driver rather than falling through to the server's 404.
	authorized := do(t, server, http.MethodPost, "/internal/runtime-control/status", `{}`, bearer(testInternalToken))
	if authorized.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (runtime driver not configured)", authorized.Code)
	}
}

func TestRuntimeControlAbsentAnswers503(t *testing.T) {
	server, _, _, _ := newTestServer(t, func(options *Options) { options.RuntimeControl = nil })

	response := do(t, server, http.MethodPost, "/internal/runtime-control/deploy", `{}`, bearer(testInternalToken))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
}

func TestRuntimeControlDoesNotShadowSiblingPaths(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	// "/internal/runtime-controller" is not the Runtime Control subtree: it must
	// reach the internal router and answer its own 404.
	response := do(t, server, http.MethodGet, "/internal/runtime-controller", "", bearer(testControlToken))
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", response.Code)
	}
}

// --- Listener configuration ----------------------------------------------

func TestAddressDefaults(t *testing.T) {
	cases := []struct {
		name   string
		config *bootstrap.Config
		want   string
	}{
		{"configured", &bootstrap.Config{ManagerHost: "0.0.0.0", Port: 9090}, "0.0.0.0:9090"},
		{"empty host and port", &bootstrap.Config{}, "127.0.0.1:8080"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := New(Options{Config: testCase.config, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
			if address := server.address(); address != testCase.want {
				t.Fatalf("address = %q, want %q", address, testCase.want)
			}
		})
	}
}

func TestNilConfigIsTolerated(t *testing.T) {
	server := New(Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})

	response := do(t, server, http.MethodGet, "/health", "", nil)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 without a control API", response.Code)
	}
}
