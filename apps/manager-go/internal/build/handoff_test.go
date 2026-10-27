package build

import (
	"context"
	"sync"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestBuildHandoffIsIdempotentAndKeepsCanceledOutcome(t *testing.T) {
	ctx := context.Background()
	executor := &fakeExecutor{gate: make(chan struct{}), started: make(chan struct{}, 1)}
	manager := NewManager(ManagerOptions{Store: newBuildStore(t), Catalog: cancellationCatalog(), Executor: executor, LogDirectory: t.TempDir()})
	t.Cleanup(func() {
		manager.queue.Cancel("child")
		close(executor.gate)
		waitForBuildCondition(t, "worker to exit", manager.queue.Idle)
	})
	job, err := manager.TriggerWithID(ctx, "child", "repo", "mcp", "reviewed", "official")
	if err != nil {
		t.Fatal(err)
	}
	waitBuildSignal(t, executor.started)
	var writers sync.WaitGroup
	for range 8 {
		writers.Go(func() {
			again, err := manager.TriggerWithID(ctx, "child", "repo", "mcp", "reviewed", "official")
			if err != nil || again.ID != job.ID || again.CreatedAt != job.CreatedAt {
				t.Errorf("duplicate handoff changed identity: %+v %v", again, err)
			}
		})
	}
	writers.Wait()
	for _, request := range []struct{ repo, mcp, ref, preset string }{
		{"other", "mcp", "reviewed", "official"}, {"repo", "other", "reviewed", "official"},
		{"repo", "mcp", "another", "official"}, {"repo", "mcp", "reviewed", ""},
	} {
		if _, err := manager.TriggerWithID(ctx, "child", request.repo, request.mcp, request.ref, request.preset); err == nil {
			t.Fatal("foreign request reused a child id")
		}
	}
	if _, err := manager.Cancel(ctx, "child"); err != nil {
		t.Fatal(err)
	}
	waitForBuildCondition(t, "canceled child to exit", manager.queue.Idle)
	again, err := manager.TriggerWithID(ctx, "child", "repo", "mcp", "reviewed", "official")
	if err != nil || again.Phase != contracts.BuildCanceled {
		t.Fatalf("redispatch restarted a canceled child: %+v %v", again, err)
	}
	jobs, err := manager.List(ctx)
	if err != nil || len(jobs) != 1 || len(executor.inputs()) != 1 {
		t.Fatalf("duplicate builds: %+v %v", jobs, err)
	}
}
