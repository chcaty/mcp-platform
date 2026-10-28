package node

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/gateway/internal/store"
)

func TestCloseRetainsDependenciesUntilPinnedRequestsExit(t *testing.T) {
	n := newTestNode(t, nil)
	tracked := &closeTrackingResources{LearnedResourceStore: n.learned}
	n.learned = tracked
	_, release := n.pinGeneration()
	t.Cleanup(release)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := n.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("close while a request is pinned = %v, want deadline", err)
	}
	if got := tracked.closes.Load(); got != 0 {
		t.Fatalf("closed shared resources while a request can still use them: %d", got)
	}
	release()
	ctx, finish := context.WithTimeout(context.Background(), time.Second)
	defer finish()
	if err := n.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := n.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tracked.closes.Load(); got != 1 {
		t.Fatalf("shared resources closed %d times, want once", got)
	}
}

func TestShutdownDeadlineCancelsActiveHTTPRequests(t *testing.T) {
	n := newTestNode(t, nil)
	entered, exited := make(chan struct{}), make(chan struct{})
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		close(exited)
	}))
	n.server = server.Config
	server.Start()
	t.Cleanup(server.Close)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		response, err := server.Client().Get(server.URL)
		if err == nil {
			_ = response.Body.Close()
		}
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("HTTP request did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := n.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown = %v, want deadline", err)
	}
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("HTTP shutdown timeout left the active connection alive")
	}
	<-finished
}

type closeTrackingResources struct {
	store.LearnedResourceStore
	closes atomic.Int32
}

func (s *closeTrackingResources) Close() error {
	s.closes.Add(1)
	return s.LearnedResourceStore.Close()
}
