package platform

import (
	"context"
	"sync"
)

// JobQueue is the in-memory work queue a manager's background workers drain.
//
// It owns the three pieces of state that make that drain correct — the pending
// ids, the number of active drains, and the concurrency limit — behind a single
// lock, so the accounting cannot drift between two copies of the algorithm.
// build.Manager (image builds) and control.ComboManager (build→deploy pipelines)
// each hold one and differ only in the handler they hand to NewJobQueue.
//
// The drain invariant: a job enqueued at the very moment a drain exits is picked
// up by an existing drain or a new one. Enqueue claims an available slot under
// the same lock as a drain's empty-queue check. A full queue does not spawn a
// goroutine for every waiting id.
//
// A JobQueue must not be copied after first use.
type JobQueue struct {
	// handle is set once by NewJobQueue and never written again, so drains may
	// read it without the lock.
	handle func(ctx context.Context, id string)

	mu          sync.Mutex
	ids         []string
	active      int
	concurrency int
}

// NewJobQueue creates a queue that runs at most concurrency jobs at once.
// Values below 1 are clamped to 1. handle is called for every id the queue pops,
// with a context that is deliberately not the enqueuing caller's.
func NewJobQueue(concurrency int, handle func(ctx context.Context, id string)) *JobQueue {
	if concurrency < 1 {
		concurrency = 1
	}
	return &JobQueue{concurrency: concurrency, handle: handle}
}

// Enqueue appends id and starts a drain only when a slot is available.
func (q *JobQueue) Enqueue(id string) {
	q.mu.Lock()
	q.ids = append(q.ids, id)
	start := q.active < q.concurrency
	if start {
		q.active++
	}
	q.mu.Unlock()
	if start {
		go q.drain()
	}
}

// Queued reports whether id is already waiting in the queue.
func (q *JobQueue) Queued(id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, candidate := range q.ids {
		if candidate == id {
			return true
		}
	}
	return false
}

// Len returns the number of queued ids, excluding the ones already being handled.
func (q *JobQueue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.ids)
}

// Concurrency returns the configured slot count.
func (q *JobQueue) Concurrency() int { return q.concurrency }

// Idle reports whether nothing is queued and no drain holds a slot. Both
// counters are read under one lock so a caller cannot see a torn "drained"
// state, which is what makes it safe to use as a test's completion condition.
func (q *JobQueue) Idle() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.active == 0 && len(q.ids) == 0
}

func (q *JobQueue) drain() {
	// Background execution must not inherit the caller's request context: a
	// build or a pipeline outlives the HTTP request that triggered it.
	ctx := context.Background()
	for {
		q.mu.Lock()
		if len(q.ids) == 0 {
			q.active--
			q.mu.Unlock()
			return
		}
		id := q.ids[0]
		q.ids = q.ids[1:]
		q.mu.Unlock()

		q.handle(ctx, id)
	}
}
