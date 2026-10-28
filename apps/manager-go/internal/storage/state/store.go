// Package state defines detached document storage and optional optimized operations.
package state

import (
	"context"
)

// Store is the storage contract used by every control-plane manager.
// Mirrors the TS Store<T> in the removed apps/manager/src/state-store.ts: a
// whole-document in-memory value, a serialised mutate that persists the result.
type Store[T any] interface {
	// Load reads the document once and returns a detached, normalized snapshot.
	Load(ctx context.Context) (T, error)
	// Get returns a deep copy of the current value; Load must have been called.
	Get() T
	// Mutate applies a mutation to the in-memory document and persists it.
	// Mutations to a given store run serially, so concurrent callers cannot
	// interleave writes. Callback inputs and results are detached from live state.
	// Clone/persistence failure leaves the published document unchanged and
	// returns the zero value; no error path exposes the live document.
	Mutate(ctx context.Context, mutator func(*T) error) (T, error)
	// Loaded reports whether Load has completed.
	Loaded() bool
}
