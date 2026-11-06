package node

import (
	"context"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/identity"
	"github.com/mcp-platform/gateway/internal/config"
)

func TestOrphanSweepRespectsRoutePublication(t *testing.T) {
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	doc := &contracts.RoutesDocument{Version: 1, ClaimMapping: identity.DefaultClaimMapping(),
		Servers: map[string]contracts.RouteServerEntry{"srv": {URL: downstream.srv.URL, Transport: "http"}}}
	empty := &contracts.RoutesDocument{Version: 1, ClaimMapping: identity.DefaultClaimMapping()}

	if err := n.applySnapshot(doc); err != nil {
		t.Fatal(err)
	}
	if err := n.applySnapshot(empty); err != nil {
		t.Fatal(err)
	}
	n.taskOrphans["srv"] = time.Now().Add(-2 * n.cfg.TaskOrphanGrace)
	// A complete reappearance and second departure can happen between two ticks.
	if err := n.applySnapshot(doc); err != nil {
		t.Fatal(err)
	}
	if err := n.applySnapshot(empty); err != nil {
		t.Fatal(err)
	}
	seedTaskRecord(t, n, "id", "srv", "", contracts.TaskStatusWorking, testUser(), nil)
	n.sweepTaskOrphans(t.Context())
	assertStatus := func(want string) {
		t.Helper()
		got, err := n.tasks.Get(t.Context(), "id", "srv")
		if err != nil || got == nil || got.Status != want {
			t.Fatalf("stored task = %+v, %v; want %s", got, err, want)
		}
	}
	assertStatus(contracts.TaskStatusWorking)

	n.taskOrphans["srv"] = time.Now().Add(-2 * n.cfg.TaskOrphanGrace)
	// A publication may be restoring this service while the sweep wakes up.
	if err := n.snapshotGate.Acquire(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	n.sweepTaskOrphans(t.Context())
	n.snapshotGate.Release(1)
	assertStatus(contracts.TaskStatusWorking)
	n.sweepTaskOrphans(t.Context())
	assertStatus(contracts.TaskStatusFailed)
}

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

func TestPodSweepRunsWithoutServerGraceAndStopsOnCancellation(t *testing.T) {
	n := newTestNode(t, func(c *config.Config) { c.TaskOrphanGrace = 0 })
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
