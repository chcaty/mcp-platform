package build

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

// Pause immediately after publishing the terminal state. An observer may now
// read the final log page and stop tailing without waiting for the worker.
type cancelLogBarrier struct {
	database.StateStore[BuildsDocument]
	published, release chan struct{}
	once               sync.Once
}

func (s *cancelLogBarrier) Mutate(ctx context.Context, change func(*BuildsDocument) error) (BuildsDocument, error) {
	document, err := s.StateStore.Mutate(ctx, change)
	if err == nil && document.Jobs["child"].Phase == contracts.BuildCanceled {
		s.once.Do(func() { close(s.published); <-s.release })
	}
	return document, err
}

func TestCanceledBuildPublishesItsFinalLogBeforeTerminalState(t *testing.T) {
	ctx := context.Background()
	store := &cancelLogBarrier{StateStore: newBuildStore(t), published: make(chan struct{}), release: make(chan struct{})}
	executor := &fakeExecutor{gate: make(chan struct{}), started: make(chan struct{}, 1)}
	manager := NewManager(ManagerOptions{Store: store, Catalog: cancellationCatalog(), Executor: executor, LogDirectory: t.TempDir()})
	t.Cleanup(func() {
		close(store.release)
		manager.queue.Cancel("child")
		close(executor.gate)
		waitForBuildCondition(t, "log writer to exit", manager.queue.Idle)
	})
	if _, err := manager.TriggerWithID(ctx, "child", "repo", "mcp", "", ""); err != nil {
		t.Fatal(err)
	}
	waitBuildSignal(t, executor.started)
	if _, err := manager.Cancel(ctx, "child"); err != nil {
		t.Fatal(err)
	}
	waitBuildSignal(t, store.published)
	lines, err := manager.ReadLog(ctx, "child", 200)
	if err != nil || !strings.Contains(strings.Join(lines, "\n"), "[build] canceled") {
		t.Fatalf("terminal state preceded its final log: %v %v", lines, err)
	}
}
