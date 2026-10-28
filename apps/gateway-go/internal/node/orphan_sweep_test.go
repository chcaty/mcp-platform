package node

import (
	"context"
	"testing"
	"time"
)

func TestCloseWaitsForOrphanSweep(t *testing.T) {
	n := newTestNode(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := n.Start(ctx); err != nil {
		t.Fatal(err)
	}
	n.mu.RLock()
	done := n.orphanDone
	n.mu.RUnlock()
	if done == nil {
		t.Fatal("orphan task sweep was not started")
	}
	closeCtx, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	if err := n.Close(closeCtx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	default:
		t.Fatal("Close returned before the orphan task sweep exited")
	}
}

func TestOrphanSweepStopsWhenParentIsCanceled(t *testing.T) {
	n := newTestNode(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := n.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		closeCtx, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		if err := n.Close(closeCtx); err != nil {
			t.Error(err)
		}
	}()
	n.mu.RLock()
	done := n.orphanDone
	n.mu.RUnlock()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("parent cancellation did not stop the orphan task sweep")
	}
}
