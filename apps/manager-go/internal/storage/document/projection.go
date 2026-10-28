package document

// ReadSnapshot implements state.SnapshotReader for trusted read-only callbacks.
// project must not mutate or retain the snapshot, perform I/O or re-enter the
// store. Use state.ReadProjection to detach selected values before exposing them.
func (s *Store[T]) ReadSnapshot(project func(T)) {
	s.mu.RLock()
	snapshot := s.value
	s.mu.RUnlock()
	// Load, Mutate and MutateEntity never change a published value in place.
	// A long history selection may safely finish against the older snapshot
	// without holding up publication of a build or deployment state change.
	project(snapshot)
}
