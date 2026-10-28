// Package work owns process-local queues and durable work dispatch.
package work

import (
	"context"
	"errors"
	"sync"
)

// ErrQueueStopped distinguishes process shutdown from an operator cancel.
var ErrQueueStopped = errors.New("job queue stopped")

// Queue is the in-memory work queue a manager's background workers drain.
//
// It owns the three pieces of state that make that drain correct — the pending
// ids, the number of active drains, and the concurrency limit — behind a single
// lock, so the accounting cannot drift between two copies of the algorithm.
// build.Manager (image builds) and pipeline.Manager (build→deploy pipelines)
// each hold one and differ only in the handler they hand to NewQueue.
//
// The drain invariant: a job enqueued at the very moment a drain exits is picked
// up by an existing drain or a new one. Enqueue claims an available slot under
// the same lock as a drain's empty-queue check. A full queue does not spawn a
// goroutine for every waiting id.
//
// A Queue must not be copied after first use.
type Queue struct {
	// handle is set once by NewQueue and never written again, so drains may
	// read it without the lock.
	handle func(ctx context.Context, id string)

	mu          sync.Mutex
	ids         []string
	pending     map[string]bool
	running     map[string]context.CancelCauseFunc
	active      int
	concurrency int
	paused      bool
	closed      bool
	stopped     chan struct{}
}

// NewQueue creates a queue that runs at most concurrency jobs at once.
// Values below 1 are clamped to 1. handle is called for every id the queue pops,
// with a context that is deliberately not the enqueuing caller's.
func NewQueue(concurrency int, handle func(ctx context.Context, id string)) *Queue {
	if concurrency < 1 {
		concurrency = 1
	}
	return &Queue{
		concurrency: concurrency, handle: handle,
		pending: make(map[string]bool), running: make(map[string]context.CancelCauseFunc),
		stopped: make(chan struct{}),
	}
}

// Enqueue appends id once and starts a drain only when a slot is available.
// An id already pending or running is ignored.
func (q *Queue) Enqueue(id string) bool {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return false
	}
	if q.pending[id] || q.running[id] != nil {
		q.mu.Unlock()
		return true
	}
	q.ids = append(q.ids, id)
	q.pending[id] = true
	start := !q.paused && q.active < q.concurrency
	if start {
		q.active++
	}
	q.mu.Unlock()
	if start {
		go q.drain()
	}
	return true
}

// Queued reports whether id is already waiting in the queue.
func (q *Queue) Queued(id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.pending[id]
}

// Cancel removes a pending id or cancels its running context. A running job
// keeps its slot until its handler returns. Managers persist cancellation before
// calling this method and guard job transitions against late handler results.
func (q *Queue) Cancel(id string) bool {
	q.mu.Lock()
	if q.pending[id] {
		for index, candidate := range q.ids {
			if candidate == id {
				copy(q.ids[index:], q.ids[index+1:])
				q.ids[len(q.ids)-1] = ""
				q.ids = q.ids[:len(q.ids)-1]
				break
			}
		}
		delete(q.pending, id)
		q.mu.Unlock()
		return true
	}
	cancel := q.running[id]
	q.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel(context.Canceled)
	return true
}

// Len returns the number of queued ids, excluding the ones already being handled.
func (q *Queue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.ids)
}

// Concurrency returns the configured slot count.
func (q *Queue) Concurrency() int { return q.concurrency }

// Idle reports whether nothing is queued and no drain holds a slot. Both
// counters are read under one lock so a caller cannot see a torn "drained"
// state, which is what makes it safe to use as a test's completion condition.
func (q *Queue) Idle() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.active == 0 && len(q.ids) == 0
}

func (q *Queue) drain() {
	// Background execution must not inherit the caller's request context: a
	// build or a pipeline outlives the HTTP request that triggered it.
	for {
		q.mu.Lock()
		if q.closed || q.paused || len(q.ids) == 0 {
			q.releaseSlot()
			q.mu.Unlock()
			return
		}
		id := q.ids[0]
		q.ids[0] = ""
		q.ids = q.ids[1:]
		delete(q.pending, id)
		ctx, cancel := context.WithCancelCause(context.Background())
		q.running[id] = cancel
		q.mu.Unlock()

		q.handle(ctx, id)
		cancel(nil)
		q.mu.Lock()
		delete(q.running, id)
		q.mu.Unlock()
	}
}
