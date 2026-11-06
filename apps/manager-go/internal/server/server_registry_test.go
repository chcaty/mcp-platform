package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/manager/internal/control"
	gatewaypublish "github.com/mcp-platform/manager/internal/gateway/publish"
	mcpregistry "github.com/mcp-platform/manager/internal/mcp/registry"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	configstore "github.com/mcp-platform/manager/internal/storage/config"
)

// --- Internal service registration ---------------------------------------

func TestInternalRegistrationWaitsForGatewayBeforeReload(t *testing.T) {
	publisher := gatewaypublish.NewPublisher(nil)
	var acknowledge atomic.Bool
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/control-status" || !acknowledge.Load() {
			http.Error(w, "not applied", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintf(w, `{"revision":%d}`, publisher.Current().Revision)
	}))
	t.Cleanup(gateway.Close)
	registry := mcpregistry.New(mcpregistry.Options{GatewayBaseURL: gateway.URL, ApplyTimeout: 100 * time.Millisecond})
	t.Cleanup(func() { _ = registry.CloseAll(context.Background()) })
	store := configstore.NewFile(filepath.Join(t.TempDir(), "config.json"))
	server, _, _, _ := newTestServer(t, func(options *Options) {
		options.Plane = control.New(control.Options{Config: store, Registry: registry, Gateway: publisher})
	})
	const target = "/internal/registry/servers/demo"
	const body = `{"url":"http://fixture.test/mcp","enabled":false,"headers":{"Authorization":"fixture-secret"}}`
	put := func() *httptest.ResponseRecorder {
		return do(t, server, http.MethodPut, target, body, bearer(testInternalToken))
	}
	if w := put(); w.Code != http.StatusInternalServerError {
		t.Fatalf("unacknowledged registration returned %d: %s", w.Code, w.Body)
	}
	if got := store.Get().MCPServers["demo"].URL; got != "http://fixture.test/mcp" {
		t.Errorf("desired configuration lost after publish failure: %q", got)
	}
	if _, exists := registry.Get("demo"); exists {
		t.Error("registry reloaded before Gateway acknowledged the desired route")
	}
	acknowledge.Store(true)
	w := put()
	var snapshot mcpstate.ServerSnapshot
	if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusOK || snapshot.ID != "demo" || snapshot.Status != mcpstate.ServerDisabled || snapshot.Config.Headers["Authorization"] != "***" {
		t.Fatalf("retry returned %d with unexpected registration or redaction", w.Code)
	}
}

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
