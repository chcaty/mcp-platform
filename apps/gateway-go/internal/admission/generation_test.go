package admission

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestQueuedProbeStaysBoundToGeneration(t *testing.T) {
	c := New(Config{Mode: ModeEnforce, SyncWait: time.Second, MaxQueue: 4})
	defer c.Close()
	var oldFree atomic.Bool
	done := make(chan *Verdict, 1)
	go func() {
		done <- c.AdmitWithProbe(t.Context(), "s", KindSync, 1, 1, func() (int, int) {
			if oldFree.Load() {
				return 1, 0
			}
			return 1, 1
		})
	}()
	waitFor(t, func() bool { return c.Counters().Waiting["s"] == 1 })
	c.Pump(func(string) (int, int) { return 100, 0 })
	select {
	case <-done:
		t.Fatal("new generation probe admitted old saturated generation")
	default:
	}
	oldFree.Store(true)
	c.Pump(func(string) (int, int) { return 0, 100 })
	select {
	case verdict := <-done:
		if !verdict.Allowed {
			t.Fatal("pinned capacity ignored")
		}
		verdict.Release()
	case <-time.After(time.Second):
		t.Fatal("pinned waiter not admitted")
	}
}

func TestPumpReservesBeforeWaiterRuns(t *testing.T) {
	c := New(Config{Mode: ModeEnforce, SyncWait: time.Second, MaxQueue: 4})
	defer c.Close()
	// A queue entry without a receiving goroutine deterministically exercises
	// the gap between the pump's signal and the waiting caller's scheduling.
	cancel := func() {}
	c.waiters["s"] = []waiter{{ch: make(chan func(), 1), cancel: cancel}}
	c.waiting = 1
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { c.Pump(func(string) (int, int) { return 1, 0 }) })
	}
	wg.Wait()
	fresh := c.Admit(context.Background(), "s", KindTask, 1, 0)
	if fresh.Allowed {
		if fresh.Release != nil {
			fresh.Release()
		}
		t.Fatal("fresh admission reused a signaled waiter's reservation")
	}
	if c.Counters().Held["s"] != 1 {
		t.Fatalf("held=%v", c.Counters().Held)
	}
}

func TestCancellationAfterPumpDoesNotLeakReservation(t *testing.T) {
	for range 100 {
		c := New(Config{Mode: ModeEnforce, SyncWait: time.Second, MaxQueue: 4})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan *Verdict, 1)
		go func() { done <- c.AdmitWithProbe(ctx, "s", KindSync, 1, 1, func() (int, int) { return 1, 0 }) }()
		waitFor(t, func() bool { return c.Counters().Waiting["s"] == 1 })
		go c.Pump(func(string) (int, int) { return 1, 0 })
		cancel()
		verdict := <-done
		if verdict.Release != nil {
			verdict.Release()
		}
		if c.Counters().Held["s"] != 0 {
			t.Fatalf("reservation leaked: %+v", c.Counters())
		}
		c.Close()
	}
}
