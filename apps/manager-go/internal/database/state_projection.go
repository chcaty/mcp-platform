package database

import "context"

// ReadProjection copies only a selected result rather than the whole document.
// project is trusted internal code: it must never mutate or retain references to
// its argument, call back into the store, or perform I/O. DocStore runs it under
// a read lock and deep-copies the result before exposing it to the caller.
// Other StateStore implementations retain the safe Get-based fallback.
func ReadProjection[T, R any](ctx context.Context, store StateStore[T], project func(T) R) (R, error) {
	var zero R
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if !store.Loaded() {
		if _, err := store.Load(ctx); err != nil {
			return zero, err
		}
	}
	var selected R
	if reader, ok := store.(interface{ readProjection(func(T)) }); ok {
		reader.readProjection(func(document T) { selected = project(document) })
	} else {
		selected = project(store.Get())
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	return deepClone(selected)
}

func (s *DocStore[T]) readProjection(project func(T)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	project(s.value)
}
