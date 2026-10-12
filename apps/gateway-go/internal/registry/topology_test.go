package registry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCanceledReloadPreservesPublishedRoute(t *testing.T) {
	old := newFakeMCP(t)
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	replacement := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer replacement.Close()
	defer close(release)
	r := New()
	defer r.CloseAll()
	config := RouteConfig{URL: old.srv.URL, Enabled: true}
	if err := r.Reload(t.Context(), "s", config); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.Reload(ctx, "s", RouteConfig{URL: replacement.URL, Enabled: true}) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("replacement never attempted connection")
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("cancelled replacement succeeded")
	}
	snapshot := r.Get("s")
	if snapshot.Config.URL != old.srv.URL || snapshot.Status != StatusConnected {
		t.Fatalf("cancelled replacement changed published route: %+v", snapshot)
	}
	if _, err := r.RawRequest(t.Context(), "s", "", "tools/call", map[string]any{"name": "echo"}, 1); err != nil {
		t.Fatal(err)
	}
}

func TestRouteMutationWaitIsCancelableAndDoesNotBlockOtherRoutes(t *testing.T) {
	r := New()
	held, err := r.lockRoute(t.Context(), "slow")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if unlock, err := r.lockRoute(ctx, "slow"); err == nil {
		unlock()
		t.Fatal("same-route lock ignored cancellation")
	}
	other, err := r.lockRoute(t.Context(), "other")
	if err != nil {
		t.Fatal(err)
	}
	other()
	held()
	r.routeMu.Lock()
	defer r.routeMu.Unlock()
	if len(r.routeLocks) != 0 {
		t.Fatalf("idle route locks leaked: %d", len(r.routeLocks))
	}
}
