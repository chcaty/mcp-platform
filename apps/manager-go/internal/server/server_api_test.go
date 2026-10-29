package server

import (
	"net/http"
	"strings"
	"testing"
)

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
		response := do(t, server, http.MethodGet, target, "", map[string]string{consoleTokenHeader: testConsoleToken})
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

	response := do(t, server, http.MethodGet, "/assets/missing.js", "", map[string]string{consoleTokenHeader: testConsoleToken})
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", response.Code)
	}
	if body := strings.TrimSpace(response.Body.String()); body != `{"error":"Not found"}` {
		t.Fatalf("body = %q, want the JSON 404", body)
	}
}

func TestNonGetUnroutedIs404(t *testing.T) {
	server, _, _, _ := newTestServer(t, nil)

	response := do(t, server, http.MethodPost, "/nothing-here", "", map[string]string{consoleTokenHeader: testConsoleToken})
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
