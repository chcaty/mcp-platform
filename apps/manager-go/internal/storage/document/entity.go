package document

import (
	"context"
	"fmt"

	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

// EnsureLoaded initializes a store when necessary without asking it to clone a
// snapshot that the caller will discard. Load remains the detached-snapshot API.
// MutateEntity implements state.EntityWriter. Use state.MutateEntity to prepare
// detached inputs and outputs before this method persists and publishes them.
func (s *Store[T]) MutateEntity(ctx context.Context, collection, id string, prepare func(T) (T, statestore.EntityChange, error)) (statestore.EntityChange, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return statestore.EntityChange{}, err
	}
	s.mu.RLock()
	current, loaded := s.value, s.loaded
	s.mu.RUnlock()
	if !loaded {
		return statestore.EntityChange{}, fmt.Errorf("DocStore.Load() must be called before MutateEntity()")
	}
	if err := s.backend.validateCollection(collection); err != nil {
		return statestore.EntityChange{}, err
	}
	candidate, change, err := prepare(current)
	if err != nil {
		return statestore.EntityChange{}, err
	}
	if err := ctx.Err(); err != nil {
		return statestore.EntityChange{}, err
	}
	if !change.Changed {
		return change, nil
	}
	if err := s.backend.persistEntity(ctx, candidate, collection, id, change); err != nil {
		return statestore.EntityChange{}, err
	}
	// Never change a published map or nested value. Readers holding an older
	// document remain safe while this new snapshot is atomically installed.
	s.mu.Lock()
	s.value = candidate
	s.mu.Unlock()
	s.notifyObservers(statestore.Change[T]{Before: current, After: candidate, Collection: collection, ID: id})
	return change, nil
}
