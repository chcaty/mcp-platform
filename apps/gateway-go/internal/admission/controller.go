// Package admission implements backpressure control for saturated MCP replicas.
//
// The TypeScript implementation tracked waiters in an array and removed a
// cancelled one with `splice`; this one keeps a per-replica slice of waiter
// channels and removes the cancelled channel by scanning it, so the same FIFO
// order holds without relying on array index arithmetic:
//   - a waiter is a channel plus a context, so cancellation is precise and no
//     timer is left behind on shutdown;
//   - release hands the freed slot to the oldest waiter first (see pump);
//   - `release` is idempotent per call, which is what makes the accounting safe
//     when a caller runs both its success and its failure path.
package admission

import (
	"context"
	"sync"
	"time"
)

// Mode controls admission behaviour.
type Mode string

const (
	ModeOff     Mode = "off"
	ModeObserve Mode = "observe"
	ModeEnforce Mode = "enforce"
)

// Kind distinguishes task-creating calls from synchronous ones.
type Kind string

const (
	KindTask Kind = "task"
	KindSync Kind = "sync"
)

// Verdict is the result of an admission decision.
type Verdict struct {
	Allowed      bool
	InFlight     int
	Capacity     int
	RetryAfterMs int
	Release      func()
}

// Config configures the admission controller.
type Config struct {
	Mode                  Mode
	MaxInFlightPerReplica int
	CeilingMultiplier     float64
	SyncWait              time.Duration
	MaxQueue              int
	RetryAfter            time.Duration
}

// Controller manages admission decisions.
type Controller struct {
	mu      sync.Mutex
	config  Config
	waiters map[string][]waiter
	granted map[string]int // admitted-but-not-yet-recorded reservations
	closed  bool

	// waiting is the total number of queued callers across every server, so the
	// per-server queue limit cannot be multiplied by the number of servers.
	waiting int

	// Counters the /metrics endpoint exposes, so an operator can see whether
	// admission helps before deciding to keep, tune or disable it.
	rejected    map[string]int
	wouldReject map[string]int
}

// maxQueueTotalFactor bounds the total queue at a multiple of the per-server
// limit, the way the Node Gateway does before it fails a caller fast: a queue
// that cannot drain in time turns a bounded wait into a timeout.
const maxQueueTotalFactor = 4

// Counters is the admission state a dashboard reads.
type Counters struct {
	Mode        Mode
	Rejected    map[string]int
	WouldReject map[string]int
	Waiting     map[string]int
	Held        map[string]int
}

// Counters returns a snapshot of the counters.
func (c *Controller) Counters() Counters {
	c.mu.Lock()
	defer c.mu.Unlock()
	counters := Counters{
		Mode:        c.config.Mode,
		Rejected:    make(map[string]int, len(c.rejected)),
		WouldReject: make(map[string]int, len(c.wouldReject)),
		Waiting:     make(map[string]int, len(c.waiters)),
		Held:        make(map[string]int, len(c.granted)),
	}
	for serverID, value := range c.rejected {
		counters.Rejected[serverID] = value
	}
	for serverID, value := range c.wouldReject {
		counters.WouldReject[serverID] = value
	}
	for serverID, queue := range c.waiters {
		if len(queue) > 0 {
			counters.Waiting[serverID] = len(queue)
		}
	}
	for serverID, value := range c.granted {
		if value > 0 {
			counters.Held[serverID] = value
		}
	}
	return counters
}

type waiter struct {
	ch     chan func()
	cancel context.CancelFunc
	probe  func() (int, int)
}

// New creates an admission controller.
func New(cfg Config) *Controller {
	if cfg.RetryAfter == 0 {
		cfg.RetryAfter = time.Second
	}
	if cfg.CeilingMultiplier == 0 {
		cfg.CeilingMultiplier = 2.0
	}
	return &Controller{
		config:      cfg,
		waiters:     make(map[string][]waiter),
		granted:     make(map[string]int),
		rejected:    make(map[string]int),
		wouldReject: make(map[string]int),
	}
}

// Enabled reports whether admission control is active.
func (c *Controller) Enabled() bool {
	return c.config.Mode != ModeOff
}

// CeilingFor computes the per-replica admission ceiling.
func (c *Controller) CeilingFor(targetActiveTasks *float64) int {
	if c.config.MaxInFlightPerReplica > 0 {
		return c.config.MaxInFlightPerReplica
	}
	if targetActiveTasks == nil || *targetActiveTasks <= 0 {
		return 0
	}
	target := int(*targetActiveTasks)
	ceiling := int(*targetActiveTasks * c.config.CeilingMultiplier)
	if ceiling < target+1 {
		ceiling = target + 1
	}
	if ceiling < 1 {
		ceiling = 1
	}
	return ceiling
}

// Capacity computes total capacity across replicas.
func Capacity(ceilingPerReplica, replicaCount int) int {
	if ceilingPerReplica <= 0 || replicaCount <= 0 {
		return 0
	}
	return ceilingPerReplica * replicaCount
}

// Admit decides whether to allow a call. For synchronous calls that exceed
// capacity, it waits up to SyncWait using a goroutine + channel pattern
// instead of Node.js Promise + setTimeout.
func (c *Controller) Admit(ctx context.Context, serverID string, kind Kind, capacity, inFlight int) *Verdict {
	return c.AdmitWithProbe(ctx, serverID, kind, capacity, inFlight, nil)
}

// AdmitWithProbe pins queued decisions to the caller routing generation.
func (c *Controller) AdmitWithProbe(ctx context.Context, serverID string, kind Kind, capacity, inFlight int, probe func() (int, int)) *Verdict {
	c.mu.Lock()

	if c.closed || ctx.Err() != nil {
		c.mu.Unlock()
		return &Verdict{Allowed: false, InFlight: inFlight, Capacity: capacity, RetryAfterMs: int(c.config.RetryAfter.Milliseconds())}
	}
	if !c.Enabled() || capacity <= 0 {
		c.mu.Unlock()
		return &Verdict{Allowed: true, InFlight: inFlight, Capacity: capacity}
	}

	// Add held reservations to the reported in-flight count.
	totalInFlight := inFlight + c.granted[serverID]

	if totalInFlight < capacity {
		release := c.grant(serverID)
		c.mu.Unlock()
		return &Verdict{
			Allowed:  true,
			InFlight: totalInFlight,
			Capacity: capacity,
			Release:  release,
		}
	}

	// Over capacity.
	if c.config.Mode == ModeObserve {
		c.wouldReject[serverID]++
		c.mu.Unlock()
		return &Verdict{
			Allowed:  true, // observe mode allows but counts
			InFlight: totalInFlight,
			Capacity: capacity,
		}
	}

	// Task-creating calls never wait.
	if kind == KindTask || c.config.SyncWait <= 0 {
		c.rejected[serverID]++
		c.mu.Unlock()
		return &Verdict{
			Allowed:      false,
			InFlight:     totalInFlight,
			Capacity:     capacity,
			RetryAfterMs: int(c.config.RetryAfter.Milliseconds()),
		}
	}

	// Check queue limits. The total is capped as well as each server's queue: a
	// caller waiting behind a queue that cannot drain in the budget is a timeout
	// with extra steps.
	queue := c.waiters[serverID]
	if len(queue) >= c.config.MaxQueue || c.waiting >= c.config.MaxQueue*maxQueueTotalFactor {
		c.rejected[serverID]++
		c.mu.Unlock()
		return &Verdict{
			Allowed:      false,
			InFlight:     totalInFlight,
			Capacity:     capacity,
			RetryAfterMs: int(c.config.RetryAfter.Milliseconds()),
		}
	}

	// Create a waiter with context-based timeout.
	waitCtx, waitCancel := context.WithTimeout(ctx, c.config.SyncWait)
	w := waiter{
		ch:     make(chan func(), 1),
		cancel: waitCancel,
		probe:  probe,
	}
	c.waiters[serverID] = append(queue, w)
	c.waiting++
	c.mu.Unlock()

	// Wait for a slot or timeout.
	select {
	case release, ok := <-w.ch:
		c.mu.Lock()
		stopped := c.closed || waitCtx.Err() != nil
		c.mu.Unlock()
		if !ok || stopped {
			waitCancel()
			if release != nil {
				release()
			}
			return &Verdict{Allowed: false, InFlight: totalInFlight, Capacity: capacity, RetryAfterMs: int(c.config.RetryAfter.Milliseconds())}
		}
		// Pump reserved globally before signaling; never take a second reservation.
		waitCancel()
		return &Verdict{
			Allowed:  true,
			InFlight: totalInFlight,
			Capacity: capacity,
			Release:  release,
		}
	case <-waitCtx.Done():
		// Timed out or parent cancelled. Remove from queue.
		c.mu.Lock()
		c.removeWaiter(serverID, w.ch)
		c.rejected[serverID]++
		c.mu.Unlock()
		// A concurrent Pump may have reserved immediately before cancellation.
		select {
		case release := <-w.ch:
			if release != nil {
				release()
			}
		default:
		}
		waitCancel()
		return &Verdict{
			Allowed:      false,
			InFlight:     totalInFlight,
			Capacity:     capacity,
			RetryAfterMs: int(c.config.RetryAfter.Milliseconds()),
		}
	}
}

// Pump wakes waiters when capacity may have freed up.
//
// The probe runs outside the controller lock: it reads the registry (and the
// node's cached backlog), so holding this lock across it would make every
// admission waiter depend on those subsystems' locks for no benefit. The queue
// itself is still only touched under the lock, and the free-slot arithmetic
// re-reads the reservations at that point.
func (c *Controller) Pump(probeFn func(serverID string) (capacity, inFlight int)) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	serverIDs := make([]string, 0, len(c.waiters))
	for serverID, queue := range c.waiters {
		if len(queue) > 0 {
			serverIDs = append(serverIDs, serverID)
		}
	}
	c.mu.Unlock()

	for _, serverID := range serverIDs {
		// Snapshot waiters before running their generation-bound probes. Never call
		// into registry/node locks while holding the admission mutex.
		c.mu.Lock()
		queue := append([]waiter(nil), c.waiters[serverID]...)
		c.mu.Unlock()
		for _, w := range queue {
			var capacity, inFlight int
			if w.probe != nil {
				capacity, inFlight = w.probe()
			} else {
				capacity, inFlight = probeFn(serverID)
			}
			c.mu.Lock()
			if c.closed {
				c.mu.Unlock()
				return
			}
			current := c.waiters[serverID]
			// Preserve FIFO and ignore a waiter that timed out while its probe ran.
			if len(current) == 0 || current[0].ch != w.ch {
				c.mu.Unlock()
				continue
			}
			if capacity <= 0 || capacity-inFlight-c.granted[serverID] <= 0 {
				c.mu.Unlock()
				break
			}
			c.removeWaiter(serverID, w.ch)
			w.ch <- c.grant(serverID)
			c.mu.Unlock()
		}
	}

}

// Close releases all waiting callers and stops accepting new ones.
func (c *Controller) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.granted = make(map[string]int)
	for _, queue := range c.waiters {
		for _, w := range queue {
			w.cancel()
			close(w.ch)
		}
	}
	c.waiters = make(map[string][]waiter)
	c.waiting = 0
}

// grant takes one unit of capacity; the returned function gives it back exactly once.
func (c *Controller) grant(serverID string) func() {
	c.granted[serverID]++
	var once sync.Once
	return func() {
		once.Do(func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.granted[serverID]--
			if c.granted[serverID] <= 0 {
				delete(c.granted, serverID)
			}
		})
	}

}

func (c *Controller) removeWaiter(serverID string, ch chan func()) {
	queue := c.waiters[serverID]
	for i, w := range queue {
		if w.ch == ch {
			c.waiters[serverID] = append(queue[:i], queue[i+1:]...)
			c.waiting--
			if len(c.waiters[serverID]) == 0 {
				delete(c.waiters, serverID)
			}
			return
		}
	}
}
