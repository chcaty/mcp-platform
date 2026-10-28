package document

import (
	"context"

	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

// Subscribe implements state.Observable. Observers receive committed, read-only
// snapshots and must not perform I/O or call back into the same store.
func (s *Store[T]) Subscribe(observer func(statestore.Change[T])) func() {
	// Subscription has no request context; Background acquisition cannot fail.
	_ = s.writeGate.Acquire(context.Background(), 1)
	if s.observers == nil {
		s.observers = make(map[uint64]func(statestore.Change[T]))
	}
	s.nextObserver++
	id := s.nextObserver
	s.observers[id] = observer
	s.writeGate.Release(1)
	return func() {
		_ = s.writeGate.Acquire(context.Background(), 1)
		delete(s.observers, id)
		s.writeGate.Release(1)
	}
}

// Writers invoke observers after persistence and publication, still serialized
// by writeGate. Notification indices therefore cannot precede visible state.
func (s *Store[T]) notifyObservers(change statestore.Change[T]) {
	for _, observer := range s.observers {
		observer(change)
	}
}
