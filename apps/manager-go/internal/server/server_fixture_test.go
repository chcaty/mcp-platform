package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/bootstrap"
	"github.com/mcp-platform/manager/internal/control"
	"github.com/mcp-platform/manager/internal/foundation/httpx"
	runtimeagent "github.com/mcp-platform/manager/internal/runtime/agent"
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

// stubLearnedResources records pushes and returns their owners.
type stubLearnedResources struct {
	remembered []contracts.LearnedResourceEntry
}

func (s *stubLearnedResources) Remember(_ context.Context, entries []contracts.LearnedResourceEntry) error {
	s.remembered = append(s.remembered, entries...)
	return nil
}

func (s *stubLearnedResources) Targets(_ context.Context, key string) ([]contracts.LearnedResourceOwner, error) {
	var owners []contracts.LearnedResourceOwner
	for _, entry := range s.remembered {
		if entry.Key == key {
			owners = append(owners, entry.Owner())
		}
	}
	return contracts.MergeLearnedResourceOwners(owners), nil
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
			httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"path": r.URL.Path})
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
	learned := &stubLearnedResources{}
	gateway := &stubSnapshotSource{changed: make(chan struct{}, 1)}

	options := Options{
		Config:  testConfig(),
		Plane:   control.New(control.Options{}),
		API:     api,
		Gateway: gateway,
		Learned: learned,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		RuntimeControl: runtimeagent.New(runtimeagent.Options{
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
	request.RemoteAddr = "127.0.0.1:12345"
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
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
