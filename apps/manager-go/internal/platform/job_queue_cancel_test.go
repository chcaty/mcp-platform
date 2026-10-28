package platform

import (
	"context"
	"testing"
	"time"
)

func receiveJob(t *testing.T, ch <-chan string) string {
	t.Helper()
	select {
	case id := <-ch:
		return id
	case <-time.After(5 * time.Second):
		t.Fatal("job did not respond")
		return ""
	}
}

func TestJobQueueCancelStopsRunningJobAndRemovesWaitingJob(t *testing.T) {
	started, stopped := make(chan string, 3), make(chan string, 3)
	queue := NewJobQueue(1, func(ctx context.Context, id string) {
		started <- id
		<-ctx.Done()
		stopped <- id
	})
	t.Cleanup(func() {
		for _, id := range []string{"running", "waiting", "next"} {
			queue.Cancel(id)
		}
		waitForJobQueue(t, "canceled workers to exit", queue.Idle)
	})
	queue.Enqueue("running")
	if got := receiveJob(t, started); got != "running" {
		t.Fatalf("first job = %q", got)
	}
	queue.Enqueue("waiting")
	queue.Enqueue("next")
	if !queue.Cancel("waiting") || queue.Queued("waiting") || queue.Len() != 1 {
		t.Fatal("waiting job was not removed")
	}
	if queue.Cancel("missing") {
		t.Fatal("an unknown job was canceled")
	}
	if !queue.Cancel("running") || receiveJob(t, stopped) != "running" {
		t.Fatal("running job did not receive cancellation")
	}
	if got := receiveJob(t, started); got != "next" {
		t.Fatalf("next job = %q; canceled waiting job must not run", got)
	}
	queue.Cancel("next")
	if got := receiveJob(t, stopped); got != "next" {
		t.Fatalf("stopped = %q", got)
	}
	waitForJobQueue(t, "queue to drain", queue.Idle)
}

func TestJobQueueDeduplicatesPendingAndRunningIDs(t *testing.T) {
	started := make(chan string, 4)
	release := make(chan struct{})
	queue := NewJobQueue(2, func(_ context.Context, id string) {
		started <- id
		<-release
	})
	t.Cleanup(func() { close(release); waitForJobQueue(t, "workers to exit", queue.Idle) })
	queue.Enqueue("first")
	if receiveJob(t, started) != "first" {
		t.Fatal("wrong first job")
	}
	queue.Enqueue("first")
	queue.Enqueue("second")
	if got := receiveJob(t, started); got != "second" {
		t.Fatalf("duplicate active job ran: %q", got)
	}
	queue.Enqueue("waiting")
	queue.Enqueue("waiting")
	if got := queue.Len(); got != 1 {
		t.Fatalf("queued %d jobs for one pending id", got)
	}
}
