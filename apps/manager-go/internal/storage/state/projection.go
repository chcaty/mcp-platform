package state

import (
	"context"

	"github.com/mcp-platform/manager/internal/foundation/jsonvalue"
)

// ReadProjection copies only a selected result rather than the whole document.
// project is trusted internal code: it must never mutate or retain references to
// its argument, call back into the store, or perform I/O. document.Store provides
// a stable immutable snapshot and deep-copies the result before exposing it.
// Other Store implementations retain the safe Get-based fallback.
func ReadProjection[T, R any](ctx context.Context, store Store[T], project func(T) R) (R, error) {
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
	if reader, ok := store.(SnapshotReader[T]); ok {
		reader.ReadSnapshot(func(document T) { selected = project(document) })
	} else {
		selected = project(store.Get())
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	return jsonvalue.Clone(selected)
}

// SnapshotReader allows a trusted projection to select data from a stable snapshot.
// The callback must not mutate or retain its argument, perform I/O or re-enter.
type SnapshotReader[T any] interface{ ReadSnapshot(func(T)) }
