package admission

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

func newController(t *testing.T, cfg Config) *Controller {
	t.Helper()
	c := New(cfg)
	t.Cleanup(c.Close)
	return c
}

func TestNewAppliesDefaults(t *testing.T) {
	t.Parallel()
	c := New(Config{})
	if c.config.RetryAfter != time.Second {
		t.Fatalf("RetryAfter default = %v, want 1s", c.config.RetryAfter)
	}
	if c.config.CeilingMultiplier != 2.0 {
		t.Fatalf("CeilingMultiplier default = %v, want 2.0", c.config.CeilingMultiplier)
	}
	// Explicit values must not be overwritten.
	c2 := New(Config{RetryAfter: 250 * time.Millisecond, CeilingMultiplier: 1.5})
	if c2.config.RetryAfter != 250*time.Millisecond || c2.config.CeilingMultiplier != 1.5 {
		t.Fatalf("explicit config overwritten: %+v", c2.config)
	}
}

func TestEnabled(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		mode Mode
		want bool
	}{
		{ModeOff, false},
		{ModeObserve, true},
		{ModeEnforce, true},
	} {
		if got := New(Config{Mode: tc.mode}).Enabled(); got != tc.want {
			t.Fatalf("Enabled(%s) = %v, want %v", tc.mode, got, tc.want)
		}
	}
}

func TestCeilingFor(t *testing.T) {
	t.Parallel()
	f := func(v float64) *float64 { return &v }

	for _, tc := range []struct {
		name     string
		max      int
		target   *float64
		mult     float64
		expected int
	}{
		{"explicit ceiling wins", 5, f(100), 1.5, 5},
		{"nil target", 0, nil, 1.5, 0},
		{"zero target", 0, f(0), 1.5, 0},
		{"negative target", 0, f(-3), 1.5, 0},
		{"default multiplier 2.0", 0, f(2), 0, 4},
		{"truncates multiplier product", 0, f(3), 1.5, 4}, // int(4.5)=4, target+1=4
		{"floor at target+1", 0, f(1), 1.5, 2},            // int(1.5)=1 -> 2
		{"large target", 0, f(10), 2, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := New(Config{MaxInFlightPerReplica: tc.max, CeilingMultiplier: tc.mult})
			if got := c.CeilingFor(tc.target); got != tc.expected {
				t.Fatalf("CeilingFor(%v) = %d, want %d", tc.target, got, tc.expected)
			}
		})
	}
}

func TestCapacity(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		ceiling, replicas, want int
	}{
		{3, 4, 12},
		{0, 4, 0},
		{3, 0, 0},
		{-1, 4, 0},
		{3, -2, 0},
	} {
		if got := Capacity(tc.ceiling, tc.replicas); got != tc.want {
			t.Fatalf("Capacity(%d,%d) = %d, want %d", tc.ceiling, tc.replicas, got, tc.want)
		}
	}
}

func TestAdmitDisabledAlwaysAllowsWithoutReservation(t *testing.T) {
	t.Parallel()
	c := newController(t, Config{Mode: ModeOff, MaxInFlightPerReplica: 1})

	v := c.Admit(context.Background(), "srv", KindTask, 1, 99)
	if !v.Allowed {
		t.Fatal("mode off must always allow")
	}
	// Pinned: no reservation is taken, so Release is nil. Callers must nil-check.
	if v.Release != nil {
		t.Fatal("pinned: disabled admission must not hand out a Release func")
	}
}

func TestAdmitZeroCapacityAllows(t *testing.T) {
	t.Parallel()
	// A server with no published ceiling gets no admission control at all.
	c := newController(t, Config{Mode: ModeEnforce, MaxInFlightPerReplica: 1})
	v := c.Admit(context.Background(), "srv", KindTask, 0, 100)
	if !v.Allowed || v.Release != nil {
		t.Fatalf("zero capacity must allow without reservation: %+v", v)
	}
}

func TestAdmitUnderCapacityTakesReservation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newController(t, Config{Mode: ModeEnforce})

	v1 := c.Admit(ctx, "srv", KindSync, 2, 0)
	if !v1.Allowed || v1.InFlight != 0 || v1.Capacity != 2 || v1.Release == nil {
		t.Fatalf("first admit: %+v", v1)
	}
	v2 := c.Admit(ctx, "srv", KindSync, 2, 0)
	if !v2.Allowed || v2.InFlight != 1 {
		t.Fatalf("second admit should see the held reservation: %+v", v2)
	}

	// The third call is over capacity (0 reported + 2 held).
	v3 := c.Admit(ctx, "srv", KindTask, 2, 0)
	if v3.Allowed {
		t.Fatalf("third admit must be rejected: %+v", v3)
	}
	if v3.RetryAfterMs != 1000 {
		t.Fatalf("RetryAfterMs = %d, want default 1000", v3.RetryAfterMs)
	}

	// Releasing a reservation frees capacity again.
	v1.Release()
	v1.Release() // idempotent: second call must not double-free
	v4 := c.Admit(ctx, "srv", KindTask, 2, 0)
	if !v4.Allowed {
		t.Fatalf("capacity should be free after Release: %+v", v4)
	}
	v2.Release()
	v4.Release()
}

func TestAdmitPerServerIsolation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newController(t, Config{Mode: ModeEnforce})

	v := c.Admit(ctx, "srv-a", KindTask, 1, 0)
	if !v.Allowed {
		t.Fatal("srv-a should be admitted")
	}
	defer v.Release()
	if got := c.Admit(ctx, "srv-b", KindTask, 1, 0); !got.Allowed {
		t.Fatal("reservations must be tracked per server")
	}
}

func TestAdmitTaskKindNeverWaits(t *testing.T) {
	t.Parallel()
	c := newController(t, Config{Mode: ModeEnforce, SyncWait: 5 * time.Second})

	started := time.Now()
	v := c.Admit(context.Background(), "srv", KindTask, 1, 1)
	if v.Allowed {
		t.Fatalf("over-capacity task call must be rejected, got %+v", v)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("task kind waited %v; task-creating calls must never wait", elapsed)
	}
}

func TestAdmitSyncWaitTimesOut(t *testing.T) {
	t.Parallel()
	c := newController(t, Config{
		Mode:       ModeEnforce,
		SyncWait:   40 * time.Millisecond,
		MaxQueue:   4,
		RetryAfter: 200 * time.Millisecond,
	})

	started := time.Now()
	v := c.Admit(context.Background(), "srv", KindSync, 1, 1)
	elapsed := time.Since(started)
	if v.Allowed {
		t.Fatalf("must time out over capacity: %+v", v)
	}
	if elapsed < 25*time.Millisecond {
		t.Fatalf("returned after %v, expected to wait ~SyncWait", elapsed)
	}
	if v.RetryAfterMs != 200 {
		t.Fatalf("RetryAfterMs = %d, want 200", v.RetryAfterMs)
	}
}

func TestAdmitSyncWaitPumpWakesWaiter(t *testing.T) {
	t.Parallel()
	c := newController(t, Config{
		Mode:     ModeEnforce,
		SyncWait: 3 * time.Second,
		MaxQueue: 4,
	})

	type result struct {
		v   *Verdict
		err error
	}
	done := make(chan result, 1)
	go func() {
		v := c.Admit(context.Background(), "srv", KindSync, 1, 1)
		if v == nil {
			done <- result{err: fmt.Errorf("nil verdict")}
			return
		}
		done <- result{v: v}
	}()

	// Wait until the waiter is registered.
	waitFor(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.waiters["srv"]) == 1
	})

	// A pump that reports a free slot must wake the waiter.
	c.Pump(func(serverID string) (int, int) {
		if serverID != "srv" {
			t.Errorf("unexpected server %q", serverID)
		}
		return 1, 0
	})

	select {
	case r := <-done:
		if r.err != nil {
			t.Fatal(r.err)
		}
		if !r.v.Allowed {
			t.Fatalf("waiter must be admitted after Pump: %+v", r.v)
		}
		if r.v.Release == nil {
			t.Fatal("admitted waiter must hold a reservation")
		}
		r.v.Release()
	case <-time.After(2 * time.Second):
		t.Fatal("waiter was not woken by Pump")
	}
}

func TestPumpIsFIFO(t *testing.T) {
	t.Parallel()
	c := newController(t, Config{
		Mode:     ModeEnforce,
		SyncWait: 3 * time.Second,
		MaxQueue: 8,
	})

	// Register two waiters in a known order.
	first := make(chan *Verdict, 1)
	second := make(chan *Verdict, 1)
	go func() { first <- c.Admit(context.Background(), "srv", KindSync, 1, 1) }()
	waitFor(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.waiters["srv"]) == 1
	})
	go func() { second <- c.Admit(context.Background(), "srv", KindSync, 1, 1) }()
	waitFor(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.waiters["srv"]) == 2
	})

	// One free slot: it must go to the FIRST waiter.
	c.Pump(func(string) (int, int) { return 1, 0 })

	select {
	case v := <-first:
		if !v.Allowed {
			t.Fatalf("first waiter must be admitted: %+v", v)
		}
		v.Release() // return the slot so the next pump sees it free
	case <-time.After(2 * time.Second):
		t.Fatal("first waiter not woken")
	}
	select {
	case v := <-second:
		t.Fatalf("second waiter must still be queued, got %+v", v)
	default:
	}

	// Second pump frees the next waiter.
	c.Pump(func(string) (int, int) { return 1, 0 })
	select {
	case v := <-second:
		if !v.Allowed {
			t.Fatalf("second waiter must be admitted: %+v", v)
		}
		v.Release()
	case <-time.After(2 * time.Second):
		t.Fatal("second waiter not woken")
	}
}

func TestAdmitMaxQueueRejects(t *testing.T) {
	t.Parallel()
	c := newController(t, Config{
		Mode:     ModeEnforce,
		SyncWait: 3 * time.Second,
		MaxQueue: 1,
	})

	blocked := make(chan *Verdict, 1)
	go func() { blocked <- c.Admit(context.Background(), "srv", KindSync, 1, 1) }()
	waitFor(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.waiters["srv"]) == 1
	})

	// The queue is full: the next sync call must be rejected immediately.
	started := time.Now()
	v := c.Admit(context.Background(), "srv", KindSync, 1, 1)
	if v.Allowed {
		t.Fatalf("queue-full call must be rejected: %+v", v)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("queue-full rejection took %v, want immediate", elapsed)
	}

	c.Close()
	select {
	case <-blocked:
	case <-time.After(2 * time.Second):
		t.Fatal("blocked waiter was not released by Close")
	}
}

func TestAdmitObserveModeAllowsOverCapacity(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := newController(t, Config{Mode: ModeObserve, SyncWait: 0})

	for i := 0; i < 5; i++ {
		v := c.Admit(ctx, "srv", KindTask, 1, 10)
		if !v.Allowed {
			t.Fatalf("observe mode must allow (and count) over-capacity calls: %+v", v)
		}
		// Pinned: observe-mode admissions over capacity do not take a
		// reservation, so Release is nil there.
		if v.Release != nil {
			t.Fatalf("pinned: observe over-capacity verdict must have nil Release, got %+v", v)
		}
	}
}

func TestAdmitContextCancellation(t *testing.T) {
	t.Parallel()
	c := newController(t, Config{
		Mode:     ModeEnforce,
		SyncWait: 5 * time.Second,
		MaxQueue: 4,
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *Verdict, 1)
	go func() { done <- c.Admit(ctx, "srv", KindSync, 1, 1) }()

	waitFor(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.waiters["srv"]) == 1
	})

	started := time.Now()
	cancel()
	select {
	case v := <-done:
		if v.Allowed {
			t.Fatalf("cancelled waiter must not be admitted: %+v", v)
		}
		if elapsed := time.Since(started); elapsed > 2*time.Second {
			t.Fatalf("cancellation took %v to take effect", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not observe context cancellation")
	}

	// The cancelled waiter must be gone from the queue.
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.waiters["srv"]) != 0 {
		t.Fatalf("cancelled waiter left in queue: %+v", c.waiters)
	}
}

func TestAdmitZeroSyncWaitRejectsImmediately(t *testing.T) {
	t.Parallel()
	c := newController(t, Config{Mode: ModeEnforce, SyncWait: 0})
	v := c.Admit(context.Background(), "srv", KindSync, 1, 1)
	if v.Allowed {
		t.Fatalf("over-capacity sync call with SyncWait<=0 must reject: %+v", v)
	}
}

func TestPumpSkipsEmptyAndZeroCapacity(t *testing.T) {
	t.Parallel()
	c := newController(t, Config{Mode: ModeEnforce, SyncWait: 2 * time.Second, MaxQueue: 4})

	blocked := make(chan *Verdict, 1)
	go func() { blocked <- c.Admit(context.Background(), "srv", KindSync, 1, 1) }()
	waitFor(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.waiters["srv"]) == 1
	})

	// capacity <= 0 must not wake anyone.
	c.Pump(func(string) (int, int) { return 0, 0 })
	select {
	case v := <-blocked:
		t.Fatalf("zero-capacity pump must not wake waiters: %+v", v)
	default:
	}

	// A pump for an unrelated server is a no-op for this queue.
	c.Pump(func(serverID string) (int, int) {
		if serverID == "srv" {
			return 1, 1 // free = 1 - 1 - 0 = 0, nothing to hand out
		}
		return 10, 0
	})
	select {
	case v := <-blocked:
		t.Fatalf("no free slot: pump must not wake waiters: %+v", v)
	default:
	}

	c.Close()
	<-blocked
}

func TestCloseStopsAdmissionAndReleasesWaiters(t *testing.T) {
	t.Parallel()
	c := New(Config{Mode: ModeEnforce, SyncWait: 5 * time.Second, MaxQueue: 4})

	blocked := make(chan *Verdict, 1)
	go func() { blocked <- c.Admit(context.Background(), "srv", KindSync, 1, 1) }()
	waitFor(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.waiters["srv"]) == 1
	})

	c.Close()

	// The pending waiter must return promptly. Which branch it takes
	// (granted via the closed channel or rejected via the cancelled wait
	// context) is timing-dependent in the implementation, so this only pins
	// that it does not hang and that the queue is drained.
	select {
	case <-blocked:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not release the pending waiter")
	}
	c.mu.Lock()
	remaining := len(c.waiters)
	c.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("waiter queue not drained by Close: %d left", remaining)
	}

	// Fresh calls after Close are allowed (treated like disabled admission).
	v := c.Admit(context.Background(), "srv", KindTask, 1, 100)
	if !v.Allowed {
		t.Fatalf("admission after Close must be allowed: %+v", v)
	}
}

// TestAdmissionBurstIsExactlyCapacity is the roadmap priority-5 load test:
// a concurrent burst against a saturated controller. Because reservations are
// tracked under the controller mutex, exactly `capacity` callers may be
// admitted while nobody releases — deterministic, no statistics needed.
func TestAdmissionBurstIsExactlyCapacity(t *testing.T) {
	t.Parallel()
	const capacity = 100
	const burst = 500

	c := newController(t, Config{Mode: ModeEnforce, RetryAfter: 50 * time.Millisecond})

	var allowed, rejected atomicCounter
	var start, done sync.WaitGroup
	start.Add(1)
	for i := 0; i < burst; i++ {
		done.Add(1)
		go func() {
			defer done.Done()
			start.Wait()
			v := c.Admit(context.Background(), "srv", KindTask, capacity, 0)
			if v.Allowed {
				allowed.inc()
				// Deliberately hold the reservation: nobody releases, so the
				// admitted count is capped at exactly `capacity`.
			} else {
				rejected.inc()
				if v.RetryAfterMs <= 0 {
					t.Error("rejected verdict must carry a positive RetryAfterMs")
				}
			}
		}()
	}
	start.Done()
	done.Wait()

	if got := allowed.get(); got != capacity {
		t.Fatalf("admitted %d of %d callers, want exactly %d (capacity)", got, burst, capacity)
	}
	if got := rejected.get(); got != burst-capacity {
		t.Fatalf("rejected %d, want %d", got, burst-capacity)
	}
}

// TestAdmissionBurstObserveModeAllowsAll is the observe-mode twin of the burst
// test: everything is allowed, still under -race.
func TestAdmissionBurstObserveModeAllowsAll(t *testing.T) {
	t.Parallel()
	const burst = 200
	c := newController(t, Config{Mode: ModeObserve})

	var allowed atomicCounter
	var start, done sync.WaitGroup
	start.Add(1)
	for i := 0; i < burst; i++ {
		done.Add(1)
		go func() {
			defer done.Done()
			start.Wait()
			if v := c.Admit(context.Background(), "srv", KindTask, 10, 0); v.Allowed {
				allowed.inc()
			}
		}()
	}
	start.Done()
	done.Wait()
	if got := allowed.get(); got != burst {
		t.Fatalf("observe mode allowed %d of %d", got, burst)
	}
}

func TestConcurrentAdmitAndPumpAndClose(t *testing.T) {
	t.Parallel()
	c := New(Config{Mode: ModeEnforce, SyncWait: 50 * time.Millisecond, MaxQueue: 8})

	var done sync.WaitGroup
	for g := 0; g < 8; g++ {
		done.Add(1)
		go func(g int) {
			defer done.Done()
			for i := 0; i < 25; i++ {
				v := c.Admit(context.Background(), fmt.Sprintf("srv-%d", i%3), KindSync, 2, i%2)
				if v != nil && v.Release != nil {
					v.Release()
				}
			}
		}(g)
	}
	for g := 0; g < 4; g++ {
		done.Add(1)
		go func() {
			defer done.Done()
			for i := 0; i < 25; i++ {
				c.Pump(func(string) (int, int) { return 2, 0 })
			}
		}()
	}
	done.Wait()
	c.Close()
}

// --- small concurrency helper ---

type atomicCounter struct {
	mu sync.Mutex
	n  int
}

func (a *atomicCounter) inc() {
	a.mu.Lock()
	a.n++
	a.mu.Unlock()
}

func (a *atomicCounter) get() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.n
}

// waitFor polls cond until true or the test deadline hits.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("condition not met within 3s")
}

// TestAdmitCapsTheTotalQueueAcrossServers pins the second queue limit.
//
// The per-server limit alone lets a caller queue behind every server in the
// fleet: `MaxQueue` per server is `MaxQueue × servers` in total, and a queue that
// cannot drain inside the wait budget is a timeout with extra steps. The Node
// Gateway caps the total at four times the per-server limit; without it this test
// would see the fresh-server caller queued instead of refused.
func TestAdmitCapsTheTotalQueueAcrossServers(t *testing.T) {
	t.Parallel()
	const perServerLimit = 3
	c := New(Config{Mode: ModeEnforce, SyncWait: time.Minute, MaxQueue: perServerLimit, RetryAfter: time.Second})
	defer c.Close()

	for server := 0; server < 4; server++ {
		for waiter := 0; waiter < perServerLimit; waiter++ {
			go func(serverID string) {
				c.Admit(context.Background(), serverID, KindSync, 1, 1)
			}(fmt.Sprintf("server-%d", server))
		}
	}
	waitFor(t, func() bool {
		total := 0
		for _, waiting := range c.Counters().Waiting {
			total += waiting
		}
		return total == 4*perServerLimit
	})

	// A fresh server still has room per server, so only the total cap can refuse
	// it — and it has to refuse *immediately*: queueing it would only spend the
	// whole wait budget before answering the same way.
	type refusal struct {
		verdict *Verdict
		elapsed time.Duration
	}
	refused := make(chan refusal, 1)
	go func() {
		start := time.Now()
		refused <- refusal{c.Admit(context.Background(), "server-fresh", KindSync, 1, 1), time.Since(start)}
	}()

	select {
	case got := <-refused:
		if got.verdict.Allowed {
			t.Fatal("the total queue cap did not refuse a caller")
		}
		if got.elapsed > 100*time.Millisecond {
			t.Fatalf("the caller waited %s before being refused: the total cap did not apply", got.elapsed)
		}
		if got.verdict.RetryAfterMs == 0 {
			t.Error("a refusal must carry a retry delay")
		}
	case <-time.After(time.Second):
		t.Fatal("the caller was not refused within 1s: the total queue cap is not enforced")
	}
}
