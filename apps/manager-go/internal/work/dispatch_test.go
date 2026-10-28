package work

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	docstore "github.com/mcp-platform/manager/internal/storage/document"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

func TestDispatcherRetriesPersistedQueuedWorkAndObservesNewCommits(t *testing.T) {
	ctx := context.Background()
	store := docstore.NewFile("", func() workDocument { return workDocument{Jobs: map[string]workItem{"retry": {"queued", "0"}}} }, nil)
	pending := trackTestWork(store)
	completed := make(chan string, 4)
	var attempts atomic.Int32
	queue := NewQueue(1, func(ctx context.Context, id string) {
		if id == "retry" && attempts.Add(1) == 1 {
			return
		} // transient pre-execution write failure
		if _, err := statestore.MutateEntity(ctx, store, "Jobs", id, func(item *workItem) (*workItem, error) { item.Phase = "done"; return item, nil }); err != nil {
			t.Error(err)
			return
		}
		completed <- id
	})
	queue.Pause()
	dispatcher := NewDispatcher(queue, pending, 5*time.Millisecond)
	t.Cleanup(func() {
		dispatcher.Stop()
		if err := dispatcher.Wait(context.Background()); err != nil {
			t.Error(err)
		}
	})
	if err := dispatcher.Start(ctx); err != nil {
		t.Fatal(err)
	}
	receive := func(want string) {
		t.Helper()
		select {
		case id := <-completed:
			if id != want {
				t.Fatalf("completed %q; want %q", id, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("durable job %q was stranded", want)
		}
	}
	receive("retry")
	if _, err := statestore.MutateEntity(ctx, store, "Jobs", "new", func(*workItem) (*workItem, error) { return &workItem{"queued", "1"}, nil }); err != nil {
		t.Fatal(err)
	}
	receive("new")
	if attempts.Load() != 2 {
		t.Fatalf("job ran %d times", attempts.Load())
	}
}
