package database

// Change describes one committed publication. An empty Collection denotes a
// bulk document mutation; otherwise only Collection/ID changed. The documents
// are trusted internal read-only inputs, like ReadProjection's input. Observers
// must not mutate them, perform I/O, or call back into the same store.
type Change[T any] struct {
	Before, After T
	Collection    string
	ID            string
}

// ObserveChanges subscribes to successful writes when the storage supports it.
// Both JSON and PostgreSQL DocStores do. Unsupported stores return false so an
// API can retain polling rather than pretend it can deliver reliable events.
func ObserveChanges[T any](store StateStore[T], observer func(Change[T])) (func(), bool) {
	observable, ok := store.(interface{ observeChanges(func(Change[T])) func() })
	if !ok || observer == nil {
		return func() {}, false
	}
	return observable.observeChanges(observer), true
}

func (s *DocStore[T]) observeChanges(observer func(Change[T])) func() {
	s.writeMu.Lock()
	if s.observers == nil {
		s.observers = make(map[uint64]func(Change[T]))
	}
	s.nextObserver++
	id := s.nextObserver
	s.observers[id] = observer
	s.writeMu.Unlock()
	return func() { s.writeMu.Lock(); delete(s.observers, id); s.writeMu.Unlock() }
}

// Writers invoke observers after persistence and publication, still serialized
// by writeMu. Notification indices therefore cannot precede visible state.
func (s *DocStore[T]) notifyObservers(change Change[T]) {
	for _, observer := range s.observers {
		observer(change)
	}
}
