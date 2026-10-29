package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mcp-platform/manager/internal/bootstrap"
)

type consoleBoundaryAPI struct{ handler http.Handler }

func (api consoleBoundaryAPI) Handler() http.Handler { return api.handler }

func consoleBoundaryServer(config *bootstrap.Config, apiHandler, mcpHandler http.Handler) *Server {
	return New(Options{
		Config: config, API: consoleBoundaryAPI{handler: apiHandler}, ManagementMCP: mcpHandler,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

func consoleBoundaryRequest(server *Server, remote, path string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.RemoteAddr = remote
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	return response
}

func TestConfiguredConsoleTokenCannotBeBypassedFromPrivateNetworks(t *testing.T) {
	server := consoleBoundaryServer(&bootstrap.Config{ConsoleAccessToken: "proxy-shared-credential"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}), nil)
	for _, remote := range []string{"127.0.0.1:5555", "10.1.2.3:5555", "[::1]:5555", "203.0.113.7:5555"} {
		for _, path := range []string{"/", "/api/servers"} {
			for _, headers := range []map[string]string{
				nil,
				{consoleTokenHeader: "incorrect"},
				{"Authorization": "Bearer proxy-shared-credential"},
				{"X-Forwarded-For": "127.0.0.1"},
			} {
				if response := consoleBoundaryRequest(server, remote, path, headers); response.Code != http.StatusForbidden {
					t.Fatalf("configured token bypassed from %s at %s: %d", remote, path, response.Code)
				}
			}
			response := consoleBoundaryRequest(server, remote, path, map[string]string{consoleTokenHeader: "proxy-shared-credential"})
			if response.Code != http.StatusOK {
				t.Fatalf("valid proxy token denied from %s at %s: %d", remote, path, response.Code)
			}
		}
	}
}

func TestManagementMCPEndpointDelegatesOutsideConsoleAdmission(t *testing.T) {
	apiCalled, mcpCalled := false, false
	server := consoleBoundaryServer(&bootstrap.Config{ConsoleAccessToken: "console-proxy-token"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiCalled = true
	}), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mcpCalled = true
		if r.Header.Get("Authorization") != "Bearer model-code" {
			t.Fatal("server modified the model credential before the MCP handler")
		}
		w.Header().Set("X-Test-Endpoint", "management-mcp")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	response := consoleBoundaryRequest(server, "203.0.113.7:60000", "/mcp/management", map[string]string{"Authorization": "Bearer model-code"})
	if !mcpCalled || apiCalled || response.Code != http.StatusUnauthorized || response.Header().Get("X-Test-Endpoint") != "management-mcp" {
		t.Fatalf("management MCP went through Console admission: mcp=%v api=%v status=%d", mcpCalled, apiCalled, response.Code)
	}
	if response := consoleBoundaryRequest(server, "203.0.113.7:60000", "/api/servers", map[string]string{"Authorization": "Bearer model-code"}); response.Code != http.StatusForbidden || apiCalled {
		t.Fatal("model MCP credential admitted direct Console API access")
	}
	missing := consoleBoundaryServer(&bootstrap.Config{}, nil, nil)
	if response := consoleBoundaryRequest(missing, "203.0.113.7:60000", "/mcp/management", nil); response.Code != http.StatusNotFound {
		t.Fatalf("missing MCP handler should return 404 before Console admission, got %d", response.Code)
	}
}
