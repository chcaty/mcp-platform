package platform

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestJobQueuePausePreservesOrderUntilResume(t *testing.T) {
	started := make(chan string, 3)
	queue := NewJobQueue(1, func(_ context.Context, id string) { started <- id })
	queue.Pause()
	queue.Enqueue("first")
	queue.Enqueue("second")
	if queue.Len() != 2 {
		t.Fatalf("paused backlog = %d", queue.Len())
	}
	select {
	case id := <-started:
		t.Fatalf("paused queue ran %q", id)
	default:
	}
	queue.Resume()
	queue.Resume()
	for _, want := range []string{"first", "second"} {
		if got := receiveJob(t, started); got != want {
			t.Fatalf("handled %q; want %q", got, want)
		}
	}
	waitForJobQueue(t, "resumed queue to drain", queue.Idle)
}

func TestJobQueueStopCancelsWorkersAndRetainsNoMemoryBacklog(t *testing.T) {
	started, stopped, release := make(chan string, 2), make(chan string, 2), make(chan struct{})
	queue := NewJobQueue(1, func(ctx context.Context, id string) {
		started <- id
		<-ctx.Done()
		if !errors.Is(context.Cause(ctx), ErrJobQueueStopped) {
			t.Errorf("stop cause = %v", context.Cause(ctx))
		}
		stopped <- id
		<-release
	})
	t.Cleanup(func() { close(release); waitForJobQueue(t, "stopped worker to exit", queue.Idle) })
	queue.Enqueue("running")
	if receiveJob(t, started) != "running" {
		t.Fatal("unexpected running job")
	}
	queue.Enqueue("pending")
	queue.Stop()
	queue.Stop()
	if receiveJob(t, stopped) != "running" {
		t.Fatal("worker missed stop")
	}
	if queue.Enqueue("rejected") || queue.Len() != 0 {
		t.Fatal("stopped queue accepted or retained work")
	}
	queue.Resume()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := queue.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait ignored its deadline: %v", err)
	}
}

func TestEmptyJobQueueStopsImmediately(t *testing.T) {
	queue := NewJobQueue(1, func(context.Context, string) { t.Error("closed queue ran work") })
	queue.Pause()
	queue.Enqueue("pending")
	queue.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := queue.Wait(ctx); err != nil || !queue.Idle() {
		t.Fatalf("empty shutdown: %v", err)
	}
}
