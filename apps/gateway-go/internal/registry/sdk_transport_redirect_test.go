package registry

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestDownstreamProbeDoesNotForwardCredentialsOnRedirect(t *testing.T) {
	var reached atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Store(true)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	registry := New()
	defer registry.CloseAll()
	_ = registry.Reload(t.Context(), "redirect", RouteConfig{
		URL: source.URL, Enabled: true, Headers: map[string]string{"Authorization": "Bearer downstream-secret"},
	})
	if reached.Load() {
		t.Fatal("downstream credentials were sent to a redirected endpoint")
	}
}

// Custom API-key headers receive exactly the same destination protection as
// Authorization and fixed internal headers. Only same-origin slash redirects
// are replayed; neither cross-origin target is contacted.
func TestAPIKeyIsNeverForwardedAcrossRedirectOrigins(t *testing.T) {
	t.Setenv("MCP_REDIRECT_TEST_KEY", "test-only-credential")
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var targetCalls atomic.Int32
			other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { targetCalls.Add(1); w.WriteHeader(http.StatusOK) }))
			defer other.Close()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Custom-Key") != "test-only-credential" {
					t.Error("initial destination did not receive configured API key")
				}
				w.Header().Set("Location", other.URL+"/mcp")
				w.WriteHeader(status)
			}))
			defer server.Close()
			reg := New()
			defer reg.CloseAll()
			err := reg.Reload(t.Context(), "cross", RouteConfig{URL: server.URL, Enabled: true, Authentication: &contracts.DownstreamAuthentication{Type: "api-key", Header: "X-Custom-Key", SecretRef: "env:MCP_REDIRECT_TEST_KEY"}})
			if err == nil {
				t.Fatal("cross-origin redirect unexpectedly succeeded")
			}
			if targetCalls.Load() != 0 {
				t.Fatal("cross-origin target was contacted")
			}
		})
	}
}
