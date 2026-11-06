package build

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/lifecycle"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

// Deliberately returns success after cancellation to exercise the late-result
// boundary independently of the BuildKit client's cooperative cancellation.
type cancelExecutor struct {
	fakeExecutor
	started, canceled, release chan struct{}
}

func (e *cancelExecutor) Build(ctx context.Context, _ ExecutionInput, _ func(string)) (ExecutionResult, error) {
	close(e.started)
	<-ctx.Done()
	close(e.canceled)
	<-e.release
	return ExecutionResult{Digest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}, nil
}

func waitBuildSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal("build did not respond")
	}
}

func cancellationCatalog() *fakeCatalog {
	catalog := newFakeCatalog()
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{Commit: "abc123", ImageRepository: "registry.test/mcp"}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{Spec: contracts.RepositorySpec{ID: "repo"}}
	return catalog
}

func TestBuildCancelPersistsRequestAndRejectsLateSuccess(t *testing.T) {
	ctx := context.Background()
	executor := &cancelExecutor{started: make(chan struct{}), canceled: make(chan struct{}), release: make(chan struct{})}
	manager := New(Options{Store: newBuildStore(t), Catalog: cancellationCatalog(), Executor: executor, LogDirectory: t.TempDir()})
	var release sync.Once
	t.Cleanup(func() {
		jobs, _ := manager.List(ctx)
		for _, job := range jobs {
			manager.queue.Cancel(job.ID)
		}
		release.Do(func() { close(executor.release) })
		waitForBuildCondition(t, "canceled build worker to exit", manager.queue.Idle)
	})
	job, err := manager.Trigger(ctx, "repo", "mcp", "")
	if err != nil {
		t.Fatal(err)
	}
	// The HTTP request may end without canceling its background build.
	waitBuildSignal(t, executor.started)
	waiting, err := manager.Trigger(ctx, "repo", "mcp", "")
	if err != nil {
		t.Fatal(err)
	}
	queued, err := manager.Cancel(ctx, waiting.ID)
	if err != nil || queued.Phase != contracts.BuildCanceled || queued.FinishedAt == "" || manager.queue.Queued(waiting.ID) {
		t.Fatalf("queued cancellation: %+v, %v", queued, err)
	}
	requested, err := manager.Cancel(ctx, job.ID)
	if err != nil || requested.Phase != contracts.BuildCanceling || requested.FinishedAt != "" {
		t.Fatalf("running cancellation: %+v, %v", requested, err)
	}
	waitBuildSignal(t, executor.canceled)
	if current, _ := manager.Job(ctx, job.ID); current.Phase != contracts.BuildCanceling {
		t.Fatalf("build reported completion before its executor exited: %+v", current)
	}
	if retried, err := manager.Retry(ctx, job.ID); err != nil || retried != nil {
		t.Fatalf("canceling build must not be retried: %+v %v", retried, err)
	}
	if _, err := manager.Cancel(ctx, job.ID); err != nil {
		t.Fatalf("repeated cancel must be idempotent: %v", err)
	}
	release.Do(func() { close(executor.release) })
	waitForBuildCondition(t, "worker to exit", manager.queue.Idle)
	finished, err := manager.Job(ctx, job.ID)
	if err != nil || finished.Phase != contracts.BuildCanceled || finished.FinishedAt == "" || finished.Digest != "" || finished.Error != "" {
		t.Fatalf("late success replaced cancellation: %+v, %v", finished, err)
	}
	if again, err := manager.Cancel(ctx, job.ID); err != nil || !reflect.DeepEqual(again, finished) {
		t.Fatalf("terminal cancellation changed: %+v, %v", again, err)
	}
}

type cancelFailStore struct {
	statestore.Store[Document]
	fail      atomic.Bool
	attempted chan struct{}
}

func (s *cancelFailStore) Mutate(ctx context.Context, change func(*Document) error) (Document, error) {
	if s.fail.Load() {
		select {
		case s.attempted <- struct{}{}:
		default:
		}
		return Document{}, errors.New("disk unavailable")
	}
	return s.Store.Mutate(ctx, change)
}

func TestBuildCancelFailureDoesNotStopExecutor(t *testing.T) {
	ctx := context.Background()
	store := &cancelFailStore{Store: newBuildStore(t)}
	executor := &fakeExecutor{gate: make(chan struct{}), started: make(chan struct{}, 1)}
	manager := New(Options{Store: store, Catalog: cancellationCatalog(), Executor: executor, LogDirectory: t.TempDir()})
	var release sync.Once
	t.Cleanup(func() {
		store.fail.Store(false)
		release.Do(func() { close(executor.gate) })
		waitForBuildCondition(t, "worker to exit", manager.queue.Idle)
	})
	job, err := manager.Trigger(ctx, "repo", "mcp", "")
	if err != nil {
		t.Fatal(err)
	}
	waitBuildSignal(t, executor.started)
	store.fail.Store(true)
	if _, err := manager.Cancel(ctx, job.ID); err == nil {
		t.Fatal("cancellation succeeded without persisting its request")
	}
	store.fail.Store(false)
	current, err := manager.Job(ctx, job.ID)
	if err != nil || current.Phase != contracts.BuildBuilding {
		t.Fatalf("failed cancel changed the job: %+v %v", current, err)
	}
	release.Do(func() { close(executor.gate) })
	waitForBuildCondition(t, "uncanceled executor to finish", manager.queue.Idle)
	if current, _ := manager.Job(ctx, job.ID); current.Phase != contracts.BuildDone {
		t.Fatalf("failed request nevertheless stopped execution: %+v", current)
	}
}

func TestBuildCancelTerminalAndRecovery(t *testing.T) {
	ctx := context.Background()
	store := newBuildStore(t)
	if _, err := store.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Mutate(ctx, func(d *Document) error {
		for _, phase := range []contracts.BuildPhase{contracts.BuildDone, contracts.BuildFailed, contracts.BuildCanceled, contracts.BuildCanceling} {
			d.Jobs[string(phase)] = contracts.BuildJob{ID: string(phase), RepoID: "repo", McpID: "mcp", Phase: phase}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	manager := New(Options{Store: store, LogDirectory: t.TempDir()})
	if job, err := manager.Cancel(ctx, "missing"); err != nil || job != nil {
		t.Fatalf("unknown cancel: %+v %v", job, err)
	}
	for _, phase := range []contracts.BuildPhase{contracts.BuildDone, contracts.BuildFailed} {
		before, _ := manager.Job(ctx, string(phase))
		if _, err := manager.Cancel(ctx, before.ID); !errors.Is(err, lifecycle.ErrNotCancelable) {
			t.Fatalf("cancel %s: %v", phase, err)
		}
		after, _ := manager.Job(ctx, before.ID)
		if !reflect.DeepEqual(before, after) {
			t.Fatal("cancel changed an already terminal job")
		}
	}
	if err := manager.PrepareRecovery(ctx); err != nil {
		t.Fatal(err)
	}
	recovered, _ := manager.Job(ctx, "canceling")
	if recovered.Phase != contracts.BuildCanceled || recovered.FinishedAt == "" || recovered.Error != "" {
		t.Fatalf("recovery restarted a canceled build: %+v", recovered)
	}
	lines, err := manager.ReadLog(ctx, "canceling", 10)
	if err != nil || !slices.Contains(lines, "[build] canceled") {
		t.Fatalf("missing final cancellation log after recovery: %v, %v", lines, err)
	}
}
