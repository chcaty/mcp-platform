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
