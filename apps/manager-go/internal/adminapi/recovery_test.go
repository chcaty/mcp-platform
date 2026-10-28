package adminapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mcp-platform/manager/internal/control"
)

func TestRuntimeRecoveryAllowsReadsAndAuthButGatesManagementWrites(t *testing.T) {
	plane := control.New(control.Options{})
	if err := plane.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	api := New(Options{Plane: plane})
	for _, test := range []struct {
		method, path, body string
		gated              bool
	}{
		{http.MethodGet, "/health", "", false},
		{http.MethodGet, "/api/servers", "", false},
		{http.MethodPost, "/api/auth/setup", "{}", false},
		{http.MethodPost, "/api/auth/login", "{}", false},
		{http.MethodPost, "/api/auth/logout", "{}", false},
		{http.MethodPost, "/api/playground/missing/tools/example/call", "{}", false},
		{http.MethodPost, "/api/unknown", "{}", false},
		{http.MethodPost, "/api/external-servers", "{}", true},
		{http.MethodPut, "/api/servers/missing/authentication", "{}", true},
		{http.MethodPost, "/api/repositories/missing/sync", "{}", true},
		{http.MethodPost, "/api/pipelines", "{}", true},
		{http.MethodPost, "/api/builds", "{}", true},
	} {
		t.Run(test.method+test.path, func(t *testing.T) {
			response := do(t, api, test.method, test.path, test.body)
			gated := response.Code == http.StatusServiceUnavailable && strings.Contains(response.Body.String(), "runtime recovery")
			if gated != test.gated {
				t.Fatalf("response=%d %s", response.Code, response.Body.String())
			}
			if gated && response.Header().Get("Retry-After") == "" {
				t.Fatal("missing retry hint")
			}
		})
	}
	if err := plane.Restore(t.Context()); err != nil {
		t.Fatal(err)
	}
	response := do(t, api, http.MethodPost, "/api/external-servers", "{}")
	if strings.Contains(response.Body.String(), "runtime recovery") {
		t.Fatal("completed startup still rejects mutation")
	}
}
