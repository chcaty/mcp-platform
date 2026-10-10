package platform

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestKeyedLockCancelsWaiterWithoutReleasingOwner(t *testing.T) {
	var lock KeyedLock // The zero value is ready for use.
	started, release, ownerDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ownerDone)
		_ = lock.Run("repo", func() error { close(started); <-release; return nil })
	}()
	<-started
	defer func() { close(release); <-ownerDone }()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- lock.RunContext(ctx, "repo", func() error {
			t.Error("canceled waiter must not execute")
			return nil
		})
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled waiter remained blocked")
	}
	lock.mu.Lock()
	refs := lock.keys["repo"].refs
	lock.mu.Unlock()
	if refs != 1 {
		t.Fatalf("owner references = %d, want 1", refs)
	}
}

func TestKeyedLockReleasesAfterPanic(t *testing.T) {
	lock := NewKeyedLock()
	func() {
		defer func() {
			if recover() == nil {
				t.Error("expected panic")
			}
		}()
		_ = lock.Run("repo", func() error { panic("operation failed") })
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := lock.RunContext(ctx, "repo", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(lock.keys) != 0 {
		t.Fatal("unused keys were not removed")
	}
}

func TestKeyedLockSerialisesSameKey(t *testing.T) {
	lock := NewKeyedLock()
	var concurrent int32
	var maxConcurrent int32
	var wait sync.WaitGroup

	for i := 0; i < 8; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if err := lock.Run("repo", func() error {
				current := atomic.AddInt32(&concurrent, 1)
				for {
					observed := atomic.LoadInt32(&maxConcurrent)
					if current <= observed || atomic.CompareAndSwapInt32(&maxConcurrent, observed, current) {
						break
					}
				}
				time.Sleep(2 * time.Millisecond)
				atomic.AddInt32(&concurrent, -1)
				return nil
			}); err != nil {
				t.Errorf("run failed: %v", err)
			}
		}()
	}
	wait.Wait()

	if maxConcurrent != 1 {
		t.Fatalf("expected operations on one key to be serialised, observed %d concurrently", maxConcurrent)
	}
}

func TestKeyedLockRunsDifferentKeysConcurrently(t *testing.T) {
	lock := NewKeyedLock()
	started := make(chan struct{}, 2)
	release := make(chan struct{})

	var wait sync.WaitGroup
	for _, key := range []string{"a", "b"} {
		wait.Add(1)
		go func(key string) {
			defer wait.Done()
			_ = lock.Run(key, func() error {
				started <- struct{}{}
				<-release
				return nil
			})
		}(key)
	}

	// Both keys must be able to hold their lock at the same time, so both
	// operations reach `started` before either is released.
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("expected different keys to run concurrently")
		}
	}
	close(release)
	wait.Wait()
}

func TestKeyedLockReleasesOnError(t *testing.T) {
	lock := NewKeyedLock()
	sentinel := errSentinel{}
	if err := lock.Run("repo", func() error { return sentinel }); err != sentinel {
		t.Fatalf("expected the operation error to propagate, got %v", err)
	}
	// A failed operation must not poison the waiters behind it.
	done := make(chan struct{})
	go func() {
		_ = lock.Run("repo", func() error { return nil })
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("expected the lock to be reusable after a failed operation")
	}
}

type errSentinel struct{}

func (errSentinel) Error() string { return "sentinel" }
