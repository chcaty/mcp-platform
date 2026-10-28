// Package keylock serializes operations by resource key.
package keylock

import (
	"context"
	"sync"

	"golang.org/x/sync/semaphore"
)

// Lock serialises work by key.
//
// Git working copies are the reason this exists: two operations that share a
// checkout directory cannot run at once — `git checkout --force` / `git clean`
// in one will delete files out from under the other. Each caller chooses the
// operation boundary that must remain exclusive. The zero value is ready for
// use; a Lock must not be copied after first use.
type Lock struct {
	mu   sync.Mutex
	keys map[string]*keyLock
}

type keyLock struct {
	gate *semaphore.Weighted
	refs int
}

// New creates an empty keyed lock.
func New() *Lock {
	return &Lock{keys: make(map[string]*keyLock)}
}

// Run executes operation exclusively for key.
//
// Errors are returned to the caller without affecting subsequent operations.
func (l *Lock) Run(key string, operation func() error) error {
	return l.RunContext(context.Background(), key, operation)
}

// RunContext waits for exclusive access to key and stops waiting when ctx is
// canceled. Canceled waiters never execute operation or block later callers.
func (l *Lock) RunContext(ctx context.Context, key string, operation func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	l.mu.Lock()
	if l.keys == nil {
		l.keys = make(map[string]*keyLock)
	}
	entry := l.keys[key]
	if entry == nil {
		entry = &keyLock{gate: semaphore.NewWeighted(1)}
		l.keys[key] = entry
	}
	entry.refs++
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(l.keys, key)
		}
		l.mu.Unlock()
	}()
	if err := entry.gate.Acquire(ctx, 1); err != nil {
		return err
	}
	defer entry.gate.Release(1)
	if err := ctx.Err(); err != nil {
		return err
	}
	return operation()
}
