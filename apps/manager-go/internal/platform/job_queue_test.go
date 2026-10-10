package platform

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"
)

// waitForJobQueue polls condition until it holds or the deadline passes. The
// queue's completion signal is Idle(), so tests need no fixed sleeps.
func waitForJobQueue(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestNewJobQueueClampsConcurrency(t *testing.T) {
	for _, testCase := range []struct{ given, want int }{
		{given: 0, want: 1},
		{given: -3, want: 1},
		{given: 1, want: 1},
		{given: 4, want: 4},
	} {
		queue := NewJobQueue(testCase.given, func(context.Context, string) {})
		if got := queue.Concurrency(); got != testCase.want {
			t.Errorf("NewJobQueue(%d).Concurrency() = %d, want %d", testCase.given, got, testCase.want)
		}
	}
}

func TestJobQueueCapsConcurrentHandlersAndDrainsEveryId(t *testing.T) {
	const concurrency, jobs = 2, 6
	var releaseOnce sync.Once
	release := make(chan struct{})
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseAll)

	var mu sync.Mutex
	var active, maximum, handled int
	queue := NewJobQueue(concurrency, func(_ context.Context, _ string) {
		mu.Lock()
		active++
		handled++
		maximum = max(maximum, active)
		mu.Unlock()
		defer func() {
			mu.Lock()
			active--
			mu.Unlock()
		}()
		<-release
	})
	for index := range jobs {
		queue.Enqueue(strconv.Itoa(index))
	}
	waitForJobQueue(t, "both slots to be taken", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return active == concurrency
	})
	// The remaining ids must wait, not start a third handler.
	if got := queue.Len(); got != jobs-concurrency {
		t.Errorf("Len() = %d while both slots were busy, want %d", got, jobs-concurrency)
	}
	if queue.Idle() {
		t.Error("Idle() = true while handlers are running")
	}
	releaseAll()
	waitForJobQueue(t, "the queue to drain", queue.Idle)

	mu.Lock()
	defer mu.Unlock()
	if handled != jobs {
		t.Errorf("handled = %d, want %d", handled, jobs)
	}
	if maximum != concurrency {
		t.Errorf("maximum concurrent handlers = %d, want %d", maximum, concurrency)
	}
}

func TestJobQueueQueuedTracksWaitingIdsOnly(t *testing.T) {
	var startedOnce sync.Once
	started := make(chan struct{})
	release := make(chan struct{})
	queue := NewJobQueue(1, func(_ context.Context, _ string) {
		startedOnce.Do(func() { close(started) })
		<-release
	})
	queue.Enqueue("first")
	<-started
	queue.Enqueue("second")

	if !queue.Queued("second") {
		t.Error("Queued(second) = false for an id waiting in the queue")
	}
	if queue.Queued("first") {
		t.Error("Queued(first) = true for an id already popped by a drain")
	}
	if got := queue.Len(); got != 1 {
		t.Errorf("Len() = %d, want 1 (the handler in flight is not queued)", got)
	}
	if queue.Idle() {
		t.Error("Idle() = true while a handler is running")
	}

	close(release)
	waitForJobQueue(t, "the queue to drain", queue.Idle)
	if got := queue.Len(); got != 0 {
		t.Errorf("Len() = %d after draining, want 0", got)
	}
}

// TestJobQueueHandlesIdEnqueuedByItsHandler pins the drain invariant from the
// inside: an id enqueued while a drain is running is picked up without any
// external kick.
func TestJobQueueHandlesIdEnqueuedByItsHandler(t *testing.T) {
	var queue *JobQueue
	handled := make(chan string, 4)
	queue = NewJobQueue(1, func(_ context.Context, id string) {
		handled <- id
		if id == "a" {
			queue.Enqueue("b")
		}
	})
	queue.Enqueue("a")
	for _, want := range []string{"a", "b"} {
		select {
		case got := <-handled:
			if got != want {
				t.Fatalf("handled %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("job %q was never handled", want)
		}
	}
	waitForJobQueue(t, "the queue to go idle", queue.Idle)
}

// TestJobQueueLosesNoIdEnqueuedAsDrainsExit is the concurrent form of the same
// invariant: producers keep enqueuing while drains finish and release their
// slots, and every id must be handled exactly once. Run under -race.
func TestJobQueueLosesNoIdEnqueuedAsDrainsExit(t *testing.T) {
	const producers, perProducer = 8, 25
	var mu sync.Mutex
	handled := map[string]int{}
	queue := NewJobQueue(2, func(_ context.Context, id string) {
		mu.Lock()
		handled[id]++
		mu.Unlock()
	})
	var producersDone sync.WaitGroup
	for producer := range producers {
		producersDone.Add(1)
		go func() {
			defer producersDone.Done()
			for index := range perProducer {
				queue.Enqueue(fmt.Sprintf("%d-%d", producer, index))
			}
		}()
	}
	producersDone.Wait()
	waitForJobQueue(t, "the queue to drain", queue.Idle)

	mu.Lock()
	defer mu.Unlock()
	if len(handled) != producers*perProducer {
		t.Fatalf("handled %d distinct ids, want %d", len(handled), producers*perProducer)
	}
	for id, count := range handled {
		if count != 1 {
			t.Fatalf("id %q was handled %d times, want 1", id, count)
		}
	}
}

// BenchmarkJobQueueBacklog measures enqueue overhead while the only worker is
// occupied. A bounded worker pool should not launch a goroutine per waiting id.
func BenchmarkJobQueueBacklog(b *testing.B) {
	started := make(chan struct{})
	release := make(chan struct{})
	queue := NewJobQueue(1, func(_ context.Context, id string) {
		if id == "first" {
			close(started)
			<-release
		}
	})
	queue.Enqueue("first")
	<-started
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		queue.Enqueue(strconv.Itoa(i))
	}
	b.StopTimer()
	close(release)
	for !queue.Idle() {
		time.Sleep(time.Millisecond)
	}
}
