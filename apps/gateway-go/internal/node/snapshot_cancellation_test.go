package node

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestCanceledSnapshotDoesNotWaitForAnotherRoutePreparation(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	peer := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(entered) })
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(peer.Close)
	t.Cleanup(func() { close(release) })
	n := newTestNode(t, nil)
	ctx, cancel := context.WithCancel(t.Context())
	first := make(chan error, 1)
	go func() { first <- n.applySnapshotContext(ctx, generationDoc(peer.URL, allAccess())) }()
	t.Cleanup(func() { cancel(); <-first })
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first preparation did not begin")
	}
	canceled, stop := context.WithCancel(t.Context())
	stop()
	done := make(chan error, 1)
	go func() { done <- n.applySnapshotContext(canceled, &contracts.RoutesDocument{Version: 1}) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled apply=%v", err)
		}
	case <-time.After(time.Second):
		cancel()
		err := <-done
		t.Fatalf("canceled snapshot waited for the other preparation: %v", err)
	}
}
