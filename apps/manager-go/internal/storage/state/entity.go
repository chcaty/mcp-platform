package state

import (
	"context"
	"fmt"
	"maps"
	"reflect"

	"github.com/mcp-platform/manager/internal/foundation/jsonvalue"
)

// EnsureLoaded initializes a store when necessary without asking it to clone a
// snapshot that the caller will discard. Load remains the detached-snapshot API.
func EnsureLoaded[T any](ctx context.Context, store Store[T]) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if store.Loaded() {
		return nil
	}
	_, err := store.Load(ctx)
	return err
}

// EntityChange is the detached result prepared for an atomic entity write.
// Value holds the candidate entry pointer; Present is false for a deletion.
type EntityChange struct {
	Value   any
	Changed bool
	Present bool
}

// MutateEntity changes one map entry, serializing with ordinary Mutate calls.
// collection is the Go map field name (and PostgreSQL document.Table.MapKey).
// The callback receives a detached entry, or nil for a missing key. Returning
// nil deletes that key. Callback inputs and returned results never alias live
// state. A callback must not change its input concurrently with this call.
//
// document.Store deep-copies only this entity, shallow-copies the changed map, and
// persists one PostgreSQL row before publication. Map copying is still O(N).
// JSON stores retain their compatible whole-file atomic replacement. Other
// Store implementations safely fall back to the original bulk Mutate API.
func MutateEntity[T, E any](ctx context.Context, store Store[T], collection, id string, mutate func(*E) (*E, error)) (*E, error) {
	if err := EnsureLoaded(ctx, store); err != nil {
		return nil, err
	}
	var output *E
	prepare := func(current T) (T, EntityChange, error) {
		snapshot := current
		value := reflect.ValueOf(&snapshot).Elem()
		if value.Kind() != reflect.Struct {
			return current, EntityChange{}, fmt.Errorf("entity document is not a struct")
		}
		field := value.FieldByName(collection)
		if !field.IsValid() || !field.CanSet() {
			return current, EntityChange{}, fmt.Errorf("document has no writable collection %s", collection)
		}
		items, ok := field.Interface().(map[string]E)
		if !ok {
			return current, EntityChange{}, fmt.Errorf("collection %s is not map[string]%s", collection, reflect.TypeFor[E]())
		}
		previous, present := items[id]
		var input *E
		if present {
			var err error
			input, err = jsonvalue.Clone(&previous)
			if err != nil {
				return current, EntityChange{}, fmt.Errorf("copy entity %s/%s: %w", collection, id, err)
			}
		}
		next, err := mutate(input)
		if err != nil {
			return current, EntityChange{}, err
		}
		// Detach any reference the callback retained or borrowed from its caller.
		candidate, err := jsonvalue.Clone(next)
		if err != nil {
			return current, EntityChange{}, fmt.Errorf("copy candidate %s/%s: %w", collection, id, err)
		}
		// Prepare the detached return value before any durable write, too.
		output, err = jsonvalue.Clone(candidate)
		if err != nil {
			return current, EntityChange{}, fmt.Errorf("copy result %s/%s: %w", collection, id, err)
		}
		change := EntityChange{Value: candidate, Present: candidate != nil}
		change.Changed = present != change.Present || (present && !reflect.DeepEqual(previous, *candidate))
		if !change.Changed {
			return current, change, nil
		}
		updated := maps.Clone(items)
		if updated == nil {
			updated = make(map[string]E)
		}
		if candidate == nil {
			delete(updated, id)
		} else {
			updated[id] = *candidate
		}
		field.Set(reflect.ValueOf(updated))
		return snapshot, change, nil
	}
	var changed EntityChange
	var err error
	if optimized, ok := store.(EntityWriter[T]); ok {
		changed, err = optimized.MutateEntity(ctx, collection, id, prepare)
	} else {
		_, err = store.Mutate(ctx, func(document *T) error {
			candidate, result, prepareErr := prepare(*document)
			if prepareErr != nil {
				return prepareErr
			}
			*document = candidate
			changed = result
			return nil
		})
	}
	if err != nil {
		return nil, err
	}
	if !changed.Present {
		return nil, nil
	}
	return output, nil
}

// EntityWriter is the optional atomic single-entity update path. The preparation
// callback must not retain or mutate references from its read-only input.
type EntityWriter[T any] interface {
	MutateEntity(context.Context, string, string, func(T) (T, EntityChange, error)) (EntityChange, error)
}
