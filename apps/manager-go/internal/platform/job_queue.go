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
// up by the next drain instead of being stranded. It holds because a drain
// releases its slot under the same lock as the empty-queue check, and because
// Enqueue always starts a drain, so an id appended after that check is seen by
// the drain Enqueue spawns.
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
// with a context that is deliberately not the enqueuing caller's (see Kick).
func NewJobQueue(concurrency int, handle func(ctx context.Context, id string)) *JobQueue {
	if concurrency < 1 {
		concurrency = 1
	}
	return &JobQueue{concurrency: concurrency, handle: handle}
}

// Enqueue appends id and starts a drain.
func (q *JobQueue) Enqueue(id string) {
	q.mu.Lock()
	q.ids = append(q.ids, id)
	q.mu.Unlock()
	go q.Kick()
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

// Kick drains the queue while holding one of the concurrency slots. The slot is
// released under the same lock as the empty-queue check, so a job enqueued at
// the very moment a drain exits is always picked up by the next drain instead
// of being stranded.
//
// It returns immediately when every slot is taken; the drains that hold them
// re-check the queue when they finish the job in hand.
func (q *JobQueue) Kick() {
	q.mu.Lock()
	if q.active >= q.concurrency {
		q.mu.Unlock()
		return
	}
	q.active++
	q.mu.Unlock()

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
