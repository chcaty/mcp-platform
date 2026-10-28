package document

import (
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

// Subscribe implements state.Observable. Observers receive committed, read-only
// snapshots and must not perform I/O or call back into the same store.
func (s *Store[T]) Subscribe(observer func(statestore.Change[T])) func() {
	s.writeMu.Lock()
	if s.observers == nil {
		s.observers = make(map[uint64]func(statestore.Change[T]))
	}
	s.nextObserver++
	id := s.nextObserver
	s.observers[id] = observer
	s.writeMu.Unlock()
	return func() { s.writeMu.Lock(); delete(s.observers, id); s.writeMu.Unlock() }
}

// Writers invoke observers after persistence and publication, still serialized
// by writeMu. Notification indices therefore cannot precede visible state.
func (s *Store[T]) notifyObservers(change statestore.Change[T]) {
	for _, observer := range s.observers {
		observer(change)
	}
}
