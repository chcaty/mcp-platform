package work

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/mcp-platform/manager/internal/platform"
)

const defaultRetryInterval = 5 * time.Second

// Dispatcher combines commit wakeups with a bounded retry cadence. A handler
// that failed before claiming a queued record cannot strand its durable work.
// Already-running ids are deduplicated by the queue, and terminal records are
// never retried. This is process-local dispatch, not a distributed claim store.
type Dispatcher struct {
	queue            *platform.JobQueue
	pending          *Pending
	interval         time.Duration
	mu               sync.Mutex
	started, stopped bool
	cancel           context.CancelFunc
	done             chan struct{}
}

func NewDispatcher(queue *platform.JobQueue, pending *Pending, retryInterval time.Duration) *Dispatcher {
	if retryInterval <= 0 {
		retryInterval = defaultRetryInterval
	}
	return &Dispatcher{queue: queue, pending: pending, interval: retryInterval, done: make(chan struct{})}
}

// Start indexes persisted work before resuming the queue. Constructors do not
// spawn goroutines; composition starts dispatch only after recovery and routing.
func (d *Dispatcher) Start(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopped {
		return platform.ErrJobQueueStopped
	}
	if d.started {
		d.queue.Resume()
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	if err := d.dispatch(ctx); err != nil {
		cancel()
		return err
	}
	d.cancel = cancel
	d.started = true
	go d.run(ctx)
	d.queue.Resume()
	return nil
}

func (d *Dispatcher) dispatch(ctx context.Context) error {
	ids, err := d.pending.IDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if !d.queue.Enqueue(id) {
			break
		}
	}
	return nil
}

func (d *Dispatcher) run(ctx context.Context) {
	defer close(d.done)
	ticker := time.NewTicker(d.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.pending.Changed():
		case <-ticker.C:
		}
		if err := d.dispatch(ctx); err != nil && ctx.Err() == nil {
			slog.Error("dispatch persisted jobs", "error", err)
		}
	}
}

// Stop stops dispatch and signals handlers; Wait must complete before the owner
// closes any database, registry or other resource handlers can still access.
func (d *Dispatcher) Stop() {
	d.mu.Lock()
	if !d.stopped {
		d.stopped = true
		if d.cancel != nil {
			d.cancel()
		}
		if !d.started {
			close(d.done)
		}
	}
	d.mu.Unlock()
	d.queue.Stop()
}

func (d *Dispatcher) Wait(ctx context.Context) error {
	if err := d.queue.Wait(ctx); err != nil {
		return err
	}
	select {
	case <-d.done:
		d.pending.Close()
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
