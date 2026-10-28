package state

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
func ObserveChanges[T any](store Store[T], observer func(Change[T])) (func(), bool) {
	observable, ok := store.(Observable[T])
	if !ok || observer == nil {
		return func() {}, false
	}
	return observable.Subscribe(observer), true
}

// Observable publishes successful commits in write order. Callbacks receive
// read-only snapshots and must not perform I/O or re-enter the same store.
type Observable[T any] interface{ Subscribe(func(Change[T])) func() }
