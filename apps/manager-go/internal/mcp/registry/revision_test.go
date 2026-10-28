package registry

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestWaitForRevisionRejectsRedirect(t *testing.T) {
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
		_, _ = w.Write([]byte(`{"revision":10}`))
	}))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer origin.Close()
	for _, client := range []*http.Client{nil, origin.Client()} {
		registry := New(Options{GatewayBaseURL: origin.URL, ControlToken: "secret", HTTPClient: client})
		err := registry.WaitForRevision(t.Context(), 10, 20*time.Millisecond)
		if err == nil || redirected.Load() != 0 {
			t.Fatalf("redirect acknowledged revision or received credentials: error = %v, requests = %d", err, redirected.Load())
		}
	}
}
