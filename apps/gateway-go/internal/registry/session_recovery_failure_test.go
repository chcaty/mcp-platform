package registry

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestFailedSessionRecoveryCanRecoverOnTheNextCall(t *testing.T) {
	fake := newFakeMCP(t)
	var initializations, executions atomic.Int64
	var expired atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		method, session := request.Header.Get("Mcp-Method"), request.Header.Get("Mcp-Session-Id")
		if expired.Load() && session == "session-1" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if method == "initialize" {
			attempt := initializations.Add(1)
			if attempt == 2 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Mcp-Session-Id", fmt.Sprintf("session-%d", attempt))
		}
		if method == "tools/call" {
			if session == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			executions.Add(1)
		}
		fake.handle(w, request)
	}))
	defer server.Close()
	r := New()
	defer r.CloseAll()
	if err := r.Reload(t.Context(), "server", RouteConfig{Enabled: true, URL: server.URL}); err != nil {
		t.Fatal(err)
	}
	expired.Store(true)
	if _, err := r.RawRequest(t.Context(), "server", "", "tools/call", map[string]any{"name": "echo"}, 1); err == nil {
		t.Fatal("first recovery must fail")
	}
	if executions.Load() != 0 {
		t.Fatal("a rejected or failed session executed the tool")
	}
	if _, err := r.RawRequest(t.Context(), "server", "", "tools/call", map[string]any{"name": "echo"}, 2); err != nil {
		t.Fatalf("fresh call did not recover after transient initialization failure: %v", err)
	}
	if initializations.Load() != 3 || executions.Load() != 1 {
		t.Fatalf("initializations=%d tool executions=%d", initializations.Load(), executions.Load())
	}
}

func TestOrdinaryToolFailuresAreNeverReplayed(t *testing.T) {
	for _, failure := range []string{"unavailable", "connection dropped"} {
		t.Run(failure, func(t *testing.T) {
			fake := newFakeMCP(t)
			var calls atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				if request.Header.Get("Mcp-Method") == "tools/call" {
					calls.Add(1)
					if failure == "unavailable" {
						w.WriteHeader(http.StatusServiceUnavailable)
					} else {
						connection, _, err := w.(http.Hijacker).Hijack()
						if err != nil {
							t.Error(err)
							return
						}
						_ = connection.Close()
					}
					return
				}
				fake.handle(w, request)
			}))
			defer server.Close()
			r := New()
			defer r.CloseAll()
			if err := r.Reload(t.Context(), "server", RouteConfig{Enabled: true, URL: server.URL}); err != nil {
				t.Fatal(err)
			}
			if _, err := r.RawRequest(t.Context(), "server", "", "tools/call", map[string]any{"name": "echo"}, 1); err == nil {
				t.Fatal("faulted tool request succeeded")
			}
			if calls.Load() != 1 {
				t.Fatalf("side-effecting call was replayed %d times", calls.Load())
			}
		})
	}
}
