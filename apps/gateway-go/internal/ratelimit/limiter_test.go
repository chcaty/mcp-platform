package ratelimit

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestLimiterAllowsUpToMaxPerWindow(t *testing.T) {
	t.Parallel()
	l := New(time.Minute, 3)

	for i := 0; i < 3; i++ {
		if !l.Allow("alice") {
			t.Fatalf("request %d should be allowed", i+1)
		}
	}
	for i := 0; i < 5; i++ {
		if l.Allow("alice") {
			t.Fatalf("request %d over the limit should be rejected", i+4)
		}
	}

	// Other subjects have their own budget.
	if !l.Allow("bob") {
		t.Fatal("independent subject must have its own window")
	}
}

func TestLimiterWindowExpiry(t *testing.T) {
	t.Parallel()
	l := New(40*time.Millisecond, 1)

	if !l.Allow("alice") {
		t.Fatal("first call must be allowed")
	}
	if l.Allow("alice") {
		t.Fatal("second call must be rejected inside the window")
	}

	// Wait well past the window with a generous margin (no flakes).
	time.Sleep(150 * time.Millisecond)
	if !l.Allow("alice") {
		t.Fatal("call must be allowed after the window reset")
	}
	if l.Allow("alice") {
		t.Fatal("budget must be consumed again after the reset")
	}
}

// TestLimiterConcurrentBurstIsExactlyMax is deterministic even under
// concurrency: the mutex serializes Allow, so exactly maxRequests calls pass
// in the first window no matter how many goroutines race for it.
func TestLimiterConcurrentBurstIsExactlyMax(t *testing.T) {
	t.Parallel()
	const max = 10
	const burst = 100

	l := New(time.Minute, max)
	var allowed int
	var mu sync.Mutex
	var start, done sync.WaitGroup
	start.Add(1)
	for i := 0; i < burst; i++ {
		done.Add(1)
		go func() {
			defer done.Done()
			start.Wait()
			if l.Allow("subject") {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	start.Done()
	done.Wait()

	if allowed != max {
		t.Fatalf("allowed %d of %d concurrent calls, want exactly %d", allowed, burst, max)
	}
}

func TestLimiterConcurrentDistinctSubjects(t *testing.T) {
	t.Parallel()
	l := New(time.Minute, 2)

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			subject := fmt.Sprintf("subject-%d", g)
			for i := 0; i < 10; i++ {
				l.Allow(subject) // must be race-free; exact counts checked above
			}
		}(g)
	}
	wg.Wait()
}

// TestPinnedZeroMaxStillAdmitsFirstCall pins a surprising edge: Allow admits
// the first call of every window unconditionally (limiter.go:38-40 creates the
// counter with count=1 before maxRequests is consulted), so
// New(window, 0) allows exactly one request per window rather than none.
func TestPinnedZeroMaxStillAdmitsFirstCall(t *testing.T) {
	t.Parallel()
	l := New(time.Minute, 0)
	if !l.Allow("alice") {
		t.Fatal("pinned: the first call of a window is always admitted")
	}
	for i := 0; i < 3; i++ {
		if l.Allow("alice") {
			t.Fatalf("call %d must be rejected with maxRequests=0", i+2)
		}
	}
}

// Expired identities must leave the map on a later request, while an active
// identity retains its current budget.
func TestExpiredCountersArePruned(t *testing.T) {
	t.Parallel()
	l := New(time.Minute, 5)
	for i := 0; i < 100; i++ {
		l.Allow(fmt.Sprintf("transient-%d", i))
	}
	l.Allow("active")
	l.mu.Lock()
	for key, counter := range l.counters {
		if key != "active" {
			counter.resetAt = time.Now().Add(-time.Second)
		}
	}
	l.lastPrunedAt = time.Now().Add(-2 * time.Minute)
	l.mu.Unlock()
	if !l.Allow("new") {
		t.Fatal("new identity should be admitted")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.counters) != 2 || l.counters["active"] == nil || l.counters["new"] == nil {
		t.Fatalf("expired counters were retained: %+v", l.counters)
	}
}
