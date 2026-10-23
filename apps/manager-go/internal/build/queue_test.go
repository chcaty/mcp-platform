package build

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

type queueTestCatalog struct {
	*fakeCatalog
	mu sync.Mutex
}

func (c *queueTestCatalog) Sync(ctx context.Context, ids []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fakeCatalog.Sync(ctx, ids)
}

type queueTestExecutor struct {
	mu      sync.Mutex
	active  int
	maximum int
	calls   int
	started chan struct{}
	release chan struct{}
}

func (e *queueTestExecutor) Probe(context.Context) (BuildkitStatus, error) {
	return BuildkitStatus{Status: BuildkitOK}, nil
}

func (e *queueTestExecutor) Build(ctx context.Context, _ ExecutionInput, _ func(string)) (ExecutionResult, error) {
	e.mu.Lock()
	e.active++
	e.calls++
	e.maximum = max(e.maximum, e.active)
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.active--
		e.mu.Unlock()
	}()
	e.started <- struct{}{}
	select {
	case <-e.release:
		return ExecutionResult{Digest: "sha256:" + strings.Repeat("c", 64)}, nil
	case <-ctx.Done():
		return ExecutionResult{}, ctx.Err()
	}
}

func TestBuildQueueRespectsConcurrencyAndDrains(t *testing.T) {
	ctx := context.Background()
	catalog := &queueTestCatalog{fakeCatalog: newFakeCatalog()}
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{Commit: "abc123", ImageRepository: "registry.example.test/mcp"}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{Spec: contracts.RepositorySpec{ID: "repo", URL: "https://example.test/repo.git"}}
	executor := &queueTestExecutor{started: make(chan struct{}, 4), release: make(chan struct{})}
	manager := NewManager(ManagerOptions{
		Store: newBuildStore(t), Catalog: catalog, Executor: executor,
		LogDirectory: t.TempDir(), Concurrency: 2,
	})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(executor.release) }) }
	t.Cleanup(func() {
		release()
		waitForBuildCondition(t, "build workers to finish", manager.queue.Idle)
	})
	jobs := []*contracts.BuildJob{}
	for range 2 {
		requestCtx, cancel := context.WithCancel(ctx)
		job, err := manager.Trigger(requestCtx, "repo", "mcp", "")
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		jobs = append(jobs, job)
	}
	for range 2 {
		select {
		case <-executor.started:
		case <-time.After(5 * time.Second):
			t.Fatal("two builds did not run concurrently after their requests ended")
		}
	}
	for range 2 {
		job, err := manager.Trigger(ctx, "repo", "mcp", "")
		if err != nil {
			t.Fatal(err)
		}
		jobs = append(jobs, job)
	}
	release()
	waitForBuildCondition(t, "queued builds to complete", func() bool {
		for _, index := range []int{0, 1, 2, 3} {
			job, err := manager.Job(ctx, jobs[index].ID)
			if err != nil || job == nil || job.Phase != contracts.BuildDone {
				return false
			}
		}
		return true
	})
	executor.mu.Lock()
	maximum, calls := executor.maximum, executor.calls
	executor.mu.Unlock()
	if maximum != 2 || calls != 4 {
		t.Errorf("executor maximum concurrency = %d, calls = %d; want 2 and 4", maximum, calls)
	}
}
