package registry

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

func TestExpiredSessionRecovery(t *testing.T) {
	for _, method := range []string{"tools/call", "tasks/get"} {
		t.Run(method, func(t *testing.T) {
			fake := newFakeMCP(t)
			var inits, calls atomic.Int64
			var expired atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Method == http.MethodDelete {
					w.WriteHeader(204)
					return
				}
				session := req.Header.Get("Mcp-Session-Id")
				if session == "" && req.Header.Get("Mcp-Method") != "server/discover" {
					w.Header().Set("Mcp-Session-Id", fmt.Sprintf("session-%d", inits.Add(1)))
				}
				if session == "session-1" && expired.Load() {
					calls.Add(1)
					w.WriteHeader(404)
					return
				}
				fake.handle(w, req)
			}))
			t.Cleanup(server.Close)
			r := New()
			t.Cleanup(r.CloseAll)
			if err := r.Reload(t.Context(), "server", RouteConfig{Enabled: true, URL: server.URL}); err != nil {
				t.Fatal(err)
			}
			expired.Store(true)
			_, err := r.RawRequest(t.Context(), "server", "", method, map[string]any{"name": "echo"}, 8)
			if method == "tools/call" && err != nil {
				t.Fatal(err)
			}
			if method == "tasks/get" && err == nil {
				t.Fatal("expired task replayed")
			}
			if inits.Load() != 2 || calls.Load() != 1 {
				t.Fatalf("initialize=%d rejected=%d", inits.Load(), calls.Load())
			}
		})
	}
}

func TestConcurrentExpiredSessionRecovery(t *testing.T) {
	fake := newFakeMCP(t)
	var inits atomic.Int64
	var expired atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodDelete {
			w.WriteHeader(204)
			return
		}
		session := req.Header.Get("Mcp-Session-Id")
		if session == "" && req.Header.Get("Mcp-Method") != "server/discover" {
			w.Header().Set("Mcp-Session-Id", fmt.Sprintf("session-%d", inits.Add(1)))
		}
		if session == "session-1" && expired.Load() {
			w.WriteHeader(404)
			return
		}
		fake.handle(w, req)
	}))
	t.Cleanup(server.Close)
	r := New()
	t.Cleanup(r.CloseAll)
	if err := r.Reload(t.Context(), "server", RouteConfig{Enabled: true, URL: server.URL}); err != nil {
		t.Fatal(err)
	}
	expired.Store(true)
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			if _, err := r.RawRequest(t.Context(), "server", "", "tools/call", map[string]any{"name": "echo"}, 9); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if inits.Load() != 2 {
		t.Fatalf("handshake storm: initialize=%d", inits.Load())
	}
}

func TestFailedSessionInitializationCanRecover(t *testing.T) {
	for _, retry := range []string{"call", "reload"} {
		t.Run(retry, func(t *testing.T) {
			fake := newFakeMCP(t)
			var inits, deleted atomic.Int64
			var expired atomic.Bool
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Method == http.MethodDelete {
					if req.Header.Get("Mcp-Session-Id") == "session-2" {
						deleted.Add(1)
					}
					w.WriteHeader(http.StatusNoContent)
					return
				}
				method, session := req.Header.Get("Mcp-Method"), req.Header.Get("Mcp-Session-Id")
				if method == "initialize" {
					w.Header().Set("Mcp-Session-Id", fmt.Sprintf("session-%d", inits.Add(1)))
				}
				if session == "session-1" && expired.Load() {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if session == "session-2" && method == "notifications/initialized" {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				fake.handle(w, req)
			}))
			t.Cleanup(endpoint.Close)
			r := New()
			t.Cleanup(r.CloseAll)
			cfg := RouteConfig{Enabled: true, URL: endpoint.URL}
			if err := r.Reload(t.Context(), "server", cfg); err != nil {
				t.Fatal(err)
			}
			expired.Store(true)
			if _, err := r.RawRequest(t.Context(), "server", "", "tools/call", map[string]any{"name": "echo"}, 8); err == nil {
				t.Fatal("failed initialized notification was accepted")
			}
			if deleted.Load() != 1 {
				t.Fatalf("failed recovered session not terminated: DELETE count=%d", deleted.Load())
			}
			if retry == "reload" {
				if err := r.Reload(t.Context(), "server", cfg); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := r.RawRequest(t.Context(), "server", "", "tools/call", map[string]any{"name": "echo"}, 9); err != nil {
				t.Fatalf("could not recover from the failed handshake: %v", err)
			}
			if inits.Load() != 3 || len(fake.requestsFor("tools/call")) != 1 {
				t.Fatalf("initialize=%d executed calls=%d; failed handshakes must never execute work", inits.Load(), len(fake.requestsFor("tools/call")))
			}
		})
	}
}
