package document

// ReadProjection copies only a selected result rather than the whole document.
// project is trusted internal code: it must never mutate or retain references to
// its argument, call back into the store, or perform I/O. Store runs it under
// a read lock and deep-copies the result before exposing it to the caller.
// Other state.Store implementations retain the safe Get-based fallback.
// ReadSnapshot implements state.SnapshotReader for trusted, read-only callbacks.
// Use state.ReadProjection to detach the selected result from stored data.
func (s *Store[T]) ReadSnapshot(project func(T)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	project(s.value)
}
