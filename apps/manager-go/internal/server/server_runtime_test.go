package server

import (
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/mcp-platform/manager/internal/bootstrap"
)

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
