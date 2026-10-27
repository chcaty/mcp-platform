package build

import (
	"context"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestBuildDispatchRecoversQueuedRecordAfterTransientClaimFailure(t *testing.T) {
	ctx := context.Background()
	store := &cancelFailStore{StateStore: newBuildStore(t), attempted: make(chan struct{}, 1)}
	executor := &fakeExecutor{}
	manager := NewManager(ManagerOptions{Store: store, Catalog: cancellationCatalog(), Executor: executor, LogDirectory: t.TempDir(), DispatchRetryInterval: time.Millisecond})
	manager.PauseWork()
	t.Cleanup(func() {
		manager.StopWork()
		if err := manager.WaitWork(ctx); err != nil {
			t.Error(err)
		}
	})
	job, err := manager.Trigger(ctx, "repo", "mcp", "")
	if err != nil {
		t.Fatal(err)
	}
	store.fail.Store(true)
	if err := manager.StartWork(ctx); err != nil {
		t.Fatal(err)
	}
	waitBuildSignal(t, store.attempted)
	current, _ := manager.Job(ctx, job.ID)
	if current.Phase != contracts.BuildQueued || len(executor.inputs()) != 0 {
		t.Fatalf("failed claim executed work: %+v", current)
	}
	store.fail.Store(false)
	waitForBuildCondition(t, "persisted queued job to complete", func() bool {
		job, err := manager.Job(ctx, job.ID)
		return err == nil && job.Phase == contracts.BuildDone
	})
}

func TestBuildStopKeepsWaitingRecordForNextStartup(t *testing.T) {
	ctx := context.Background()
	store := newBuildStore(t)
	manager := NewManager(ManagerOptions{Store: store, LogDirectory: t.TempDir()})
	manager.PauseWork()
	job, err := manager.Trigger(ctx, "repo", "mcp", "")
	if err != nil {
		t.Fatal(err)
	}
	manager.StopWork()
	if err := manager.WaitWork(ctx); err != nil {
		t.Fatal(err)
	}
	current, _ := manager.Job(ctx, job.ID)
	if current.Phase != contracts.BuildQueued || current.FinishedAt != "" {
		t.Fatalf("shutdown discarded queued state: %+v", current)
	}
	executor := &fakeExecutor{}
	restarted := NewManager(ManagerOptions{Store: store, Catalog: cancellationCatalog(), Executor: executor, LogDirectory: t.TempDir()})
	t.Cleanup(func() { restarted.StopWork(); _ = restarted.WaitWork(ctx) })
	if err := restarted.PrepareRecovery(ctx); err != nil {
		t.Fatal(err)
	}
	waitForBuildCondition(t, "queued job after restart", func() bool { job, _ := restarted.Job(ctx, job.ID); return job.Phase == contracts.BuildDone })
}
