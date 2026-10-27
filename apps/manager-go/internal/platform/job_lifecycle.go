package platform

import "context"

// Pause holds waiting work without interrupting a handler already running.
// Startup uses it before recovery so every subsystem is ready before dispatch.
func (q *JobQueue) Pause() {
	q.mu.Lock()
	q.paused = true
	q.mu.Unlock()
}

// Resume starts available workers. A stopped queue cannot be restarted.
func (q *JobQueue) Resume() {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	q.paused = false
	count := min(q.concurrency-q.active, len(q.ids))
	q.active += count
	q.mu.Unlock()
	for range count {
		go q.drain()
	}
}

// Stop rejects new dispatch, drops the memory backlog and cancels active
// handlers. The persisted job records remain the source for the next startup.
// Stop does not wait; callers stop dependent queues before waiting for either.
func (q *JobQueue) Stop() {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	q.closed = true
	q.ids = nil
	clear(q.pending)
	cancels := make([]context.CancelCauseFunc, 0, len(q.running))
	for _, cancel := range q.running {
		cancels = append(cancels, cancel)
	}
	if q.active == 0 {
		close(q.stopped)
	}
	q.mu.Unlock()
	for _, cancel := range cancels {
		cancel(ErrJobQueueStopped)
	}
}

// Wait waits for all handlers to exit after Stop. It never closes resources a
// running handler may still use; the owner decides how to handle its deadline.
func (q *JobQueue) Wait(ctx context.Context) error {
	select {
	case <-q.stopped:
		return nil
	default:
	}
	select {
	case <-q.stopped:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// releaseSlot runs under q.mu whenever a drain exits.
func (q *JobQueue) releaseSlot() {
	q.active--
	if q.closed && q.active == 0 {
		close(q.stopped)
	}
}
