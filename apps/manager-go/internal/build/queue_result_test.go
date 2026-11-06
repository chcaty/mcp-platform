package build

import (
	"context"
	"errors"
	"testing"

	"github.com/mcp-platform/contracts"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

type terminalWriteFailure struct {
	statestore.Store[Document]
	failPhase contracts.BuildPhase
	rejected  chan struct{}
}

func (s *terminalWriteFailure) Mutate(ctx context.Context, change func(*Document) error) (Document, error) {
	return s.Store.Mutate(ctx, func(d *Document) error {
		if err := change(d); err != nil {
			return err
		}
		if d.Jobs["child"].Phase == s.failPhase {
			select {
			case <-s.rejected:
			default:
				close(s.rejected)
				return errors.New("temporary storage failure")
			}
		}
		return nil
	})
}

func TestBuildRetainsExecutorResultAfterTransientTerminalWriteFailure(t *testing.T) {
	for _, tc := range []struct {
		name     string
		phase    contracts.BuildPhase
		buildErr error
	}{
		{"done", contracts.BuildDone, nil},
		{"failed", contracts.BuildFailed, errors.New("registry refused image")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			store := &terminalWriteFailure{Store: newBuildStore(t), failPhase: tc.phase, rejected: make(chan struct{})}
			executor := &fakeExecutor{err: tc.buildErr}
			manager := New(Options{Store: store, Catalog: cancellationCatalog(), Executor: executor, LogDirectory: t.TempDir()})
			t.Cleanup(func() { manager.StopWork(); _ = manager.WaitWork(context.Background()) })
			if _, err := manager.TriggerWithID(ctx, "child", "repo", "mcp", "", ""); err != nil {
				t.Fatal(err)
			}
			waitBuildSignal(t, store.rejected)
			waitForBuildCondition(t, "terminal write retry", manager.queue.Idle)
			job, err := manager.Job(ctx, "child")
			if err != nil || job == nil || job.Phase != tc.phase || job.FinishedAt == "" {
				t.Fatalf("executor result lost: job=%+v err=%v", job, err)
			}
			if (tc.buildErr == nil && job.Digest == "") || (tc.buildErr != nil && job.Error != tc.buildErr.Error()) {
				t.Fatalf("incorrect terminal result: digest=%q error=%q", job.Digest, job.Error)
			}
			if got := len(executor.inputs()); got != 1 {
				t.Fatalf("build called %d times, want 1", got)
			}
		})
	}
}

func TestCancelWinsWhileBuildResultWaitsForStorage(t *testing.T) {
	ctx := t.Context()
	store := &terminalWriteFailure{Store: newBuildStore(t), failPhase: contracts.BuildDone, rejected: make(chan struct{})}
	manager := New(Options{Store: store, Catalog: cancellationCatalog(), Executor: &fakeExecutor{}, LogDirectory: t.TempDir()})
	t.Cleanup(func() { manager.StopWork(); _ = manager.WaitWork(context.Background()) })
	if _, err := manager.TriggerWithID(ctx, "child", "repo", "mcp", "", ""); err != nil {
		t.Fatal(err)
	}
	waitBuildSignal(t, store.rejected)
	if _, err := manager.Cancel(ctx, "child"); err != nil {
		t.Fatal(err)
	}
	waitForBuildCondition(t, "canceled worker to finish", manager.queue.Idle)
	job, err := manager.Job(ctx, "child")
	if err != nil || job == nil || job.Phase != contracts.BuildCanceled || job.Digest != "" {
		t.Fatalf("late result replaced cancellation: job=%+v err=%v", job, err)
	}
}
