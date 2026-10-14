package server

import (
	"net/http"
	"testing"
)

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
