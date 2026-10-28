package registry

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestSessionReloadReuseAndRemoval(t *testing.T) {
	fake := newFakeMCP(t)
	var initialized, deleted atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodDelete {
			if req.Header.Get("Mcp-Session-Id") != "replica-session" {
				t.Error("DELETE missing session")
			}
			deleted.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if req.Header.Get("Mcp-Session-Id") == "" && req.Header.Get("Mcp-Method") != "server/discover" {
			initialized.Add(1)
			w.Header().Set("Mcp-Session-Id", "replica-session")
		}
		fake.handle(w, req)
	}))
	t.Cleanup(server.Close)
	r := New()
	t.Cleanup(r.CloseAll)
	config := RouteConfig{Enabled: true, URL: server.URL}
	for range 2 {
		if err := r.Reload(context.Background(), "server", config); err != nil {
			t.Fatal(err)
		}
	}
	if initialized.Load() != 1 || deleted.Load() != 0 {
		t.Fatalf("unchanged reload: initialize=%d DELETE=%d", initialized.Load(), deleted.Load())
	}
	r.Remove("server")
	r.Remove("server")
	r.CloseAll()
	if deleted.Load() != 1 {
		t.Fatalf("DELETE count=%d, want 1", deleted.Load())
	}
}

func TestSessionCleanupTopologyChanges(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*Registry, RouteConfig)
		status int
	}{
		{"disable", func(r *Registry, c RouteConfig) { c.Enabled = false; _ = r.Reload(t.Context(), "server", c) }, 204},
		{"replace credentials", func(r *Registry, c RouteConfig) {
			c.Headers = map[string]string{"Authorization": "Bearer new"}
			_ = r.Reload(t.Context(), "server", c)
		}, 204},
		{"close", func(r *Registry, c RouteConfig) { r.CloseAll() }, 204},
		{"expired session", func(r *Registry, c RouteConfig) { r.Remove("server") }, 404},
		{"termination unsupported", func(r *Registry, c RouteConfig) { r.Remove("server") }, 405},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := newFakeMCP(t)
			var deleted atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Method == http.MethodDelete {
					count := deleted.Add(1)
					if count == 1 && (req.Header.Get("Authorization") != "Bearer old" || req.Header.Get("Mcp-Protocol-Version") != "2025-03-26") {
						t.Error("cleanup did not retain old credentials and negotiated protocol")
					}
					w.WriteHeader(test.status)
					return
				}
				w.Header().Set("Mcp-Session-Id", "session")
				fake.handle(w, req)
			}))
			t.Cleanup(server.Close)
			r := New()
			t.Cleanup(r.CloseAll)
			config := RouteConfig{Enabled: true, URL: server.URL, Headers: map[string]string{"Authorization": "Bearer old"}}
			if err := r.Reload(t.Context(), "server", config); err != nil {
				t.Fatal(err)
			}
			test.change(r, config)
			if deleted.Load() != 1 {
				t.Fatalf("DELETE=%d, want 1", deleted.Load())
			}
		})
	}
}

func TestSessionPreservedWhenPodStartsDraining(t *testing.T) {
	fake := newFakeMCP(t)
	r := New()
	t.Cleanup(r.CloseAll)
	config := RouteConfig{Enabled: true, Pods: []contracts.RoutePodEntry{{PodID: "pod", URL: fake.srv.URL, Status: "ready"}}}
	if err := r.Reload(t.Context(), "server", config); err != nil {
		t.Fatal(err)
	}
	config.Pods = []contracts.RoutePodEntry{{PodID: "pod", URL: fake.srv.URL, Status: "draining"}}
	if err := r.Reload(t.Context(), "server", config); err != nil {
		t.Fatal(err)
	}
	if len(fake.requestsFor("initialize")) != 1 {
		t.Fatal("draining replica reinitialized")
	}
	if r.Get("server").Pods[0].Status != "draining" {
		t.Fatal("pod status not updated")
	}
}

func TestSessionShutdownCancelsActiveExchangeOnDeadline(t *testing.T) {
	fake := newFakeMCP(t)
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("X-Test-Call") == "yes" {
			_, _ = io.Copy(io.Discard, req.Body)
			close(started)
			<-req.Context().Done()
			return
		}
		fake.handle(w, req)
	}))
	t.Cleanup(server.Close)
	r := New()
	config := RouteConfig{Enabled: true, URL: server.URL}
	if err := r.Reload(t.Context(), "server", config); err != nil {
		t.Fatal(err)
	}
	conn := r.servers["server"].connections[""]
	config.Headers = map[string]string{"X-Test-Call": "yes"}
	completed := make(chan error, 1)
	go func() { _, err := r.exchange(t.Context(), conn, config, "tools/call", nil, 9); completed <- err }()
	<-started
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := r.CloseAllContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("shutdown error=%v", err)
	}
	if err := <-completed; err == nil {
		t.Fatal("active exchange not canceled")
	}
}

func TestSessionRemovalDrainsActiveExchange(t *testing.T) {
	fake := newFakeMCP(t)
	started, release, deleted := make(chan struct{}), make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodDelete {
			close(deleted)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Mcp-Session-Id", "replica-session")
		if req.Header.Get("X-Test-Call") == "yes" {
			close(started)
			<-release
		}
		fake.handle(w, req)
	}))
	t.Cleanup(server.Close)
	r := New()
	t.Cleanup(r.CloseAll)
	config := RouteConfig{Enabled: true, URL: server.URL}
	if err := r.Reload(context.Background(), "server", config); err != nil {
		t.Fatal(err)
	}
	// A separate header-bearing config marks only the request under test.
	config.Headers = map[string]string{"X-Test-Call": "yes"}
	r.mu.RLock()
	conn := r.servers["server"].connections[""]
	r.mu.RUnlock()
	completed := make(chan error, 1)
	go func() {
		_, err := r.exchange(context.Background(), conn, config, "tools/call", map[string]any{"name": "echo"}, 7)
		completed <- err
	}()
	<-started
	removed := make(chan struct{})
	go func() { r.Remove("server"); close(removed) }()
	select {
	case <-deleted:
		t.Error("session deleted while request active")
	default:
	}
	close(release)
	if err := <-completed; err != nil {
		t.Fatal(err)
	}
	<-removed
	select {
	case <-deleted:
	default:
		t.Fatal("session not deleted after draining")
	}
	if _, err := r.exchange(context.Background(), conn, config, "tools/call", nil, 8); err == nil {
		t.Fatal("retired connection accepted request")
	}
}
