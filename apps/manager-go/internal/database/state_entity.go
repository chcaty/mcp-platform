package database

import (
	"context"
	"fmt"
	"maps"
	"reflect"
)

// EnsureLoaded initializes a store when necessary without asking it to clone a
// snapshot that the caller will discard. Load remains the detached-snapshot API.
func EnsureLoaded[T any](ctx context.Context, store StateStore[T]) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if store.Loaded() {
		return nil
	}
	_, err := store.Load(ctx)
	return err
}

type entityChange struct {
	value   any
	changed bool
	present bool
}

// MutateEntity changes one map entry, serializing with ordinary Mutate calls.
// collection is the Go map field name (and PostgreSQL PgStateTable.MapKey).
// The callback receives a detached entry, or nil for a missing key. Returning
// nil deletes that key. Callback inputs and returned results never alias live
// state. A callback must not change its input concurrently with this call.
//
// DocStore deep-copies only this entity, shallow-copies the changed map, and
// persists one PostgreSQL row before publication. Map copying is still O(N).
// JSON stores retain their compatible whole-file atomic replacement. Other
// StateStore implementations safely fall back to the original bulk Mutate API.
func MutateEntity[T, E any](ctx context.Context, store StateStore[T], collection, id string, mutate func(*E) (*E, error)) (*E, error) {
	if err := EnsureLoaded(ctx, store); err != nil {
		return nil, err
	}
	var output *E
	prepare := func(current T) (T, entityChange, error) {
		snapshot := current
		value := reflect.ValueOf(&snapshot).Elem()
		if value.Kind() != reflect.Struct {
			return current, entityChange{}, fmt.Errorf("entity document is not a struct")
		}
		field := value.FieldByName(collection)
		if !field.IsValid() || !field.CanSet() {
			return current, entityChange{}, fmt.Errorf("document has no writable collection %s", collection)
		}
		items, ok := field.Interface().(map[string]E)
		if !ok {
			return current, entityChange{}, fmt.Errorf("collection %s is not map[string]%s", collection, reflect.TypeFor[E]())
		}
		previous, present := items[id]
		var input *E
		if present {
			var err error
			input, err = deepClone(&previous)
			if err != nil {
				return current, entityChange{}, fmt.Errorf("copy entity %s/%s: %w", collection, id, err)
			}
		}
		next, err := mutate(input)
		if err != nil {
			return current, entityChange{}, err
		}
		// Detach any reference the callback retained or borrowed from its caller.
		candidate, err := deepClone(next)
		if err != nil {
			return current, entityChange{}, fmt.Errorf("copy candidate %s/%s: %w", collection, id, err)
		}
		// Prepare the detached return value before any durable write, too.
		output, err = deepClone(candidate)
		if err != nil {
			return current, entityChange{}, fmt.Errorf("copy result %s/%s: %w", collection, id, err)
		}
		change := entityChange{value: candidate, present: candidate != nil}
		change.changed = present != change.present || (present && !reflect.DeepEqual(previous, *candidate))
		if !change.changed {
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
	var changed entityChange
	var err error
	if optimized, ok := store.(interface {
		mutateEntity(context.Context, string, string, func(T) (T, entityChange, error)) (entityChange, error)
	}); ok {
		changed, err = optimized.mutateEntity(ctx, collection, id, prepare)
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
	if !changed.present {
		return nil, nil
	}
	return output, nil
}

func (s *DocStore[T]) mutateEntity(ctx context.Context, collection, id string, prepare func(T) (T, entityChange, error)) (entityChange, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return entityChange{}, err
	}
	s.mu.RLock()
	current, loaded := s.value, s.loaded
	s.mu.RUnlock()
	if !loaded {
		return entityChange{}, fmt.Errorf("DocStore.Load() must be called before MutateEntity()")
	}
	if err := s.backend.validateCollection(collection); err != nil {
		return entityChange{}, err
	}
	candidate, change, err := prepare(current)
	if err != nil {
		return entityChange{}, err
	}
	if err := ctx.Err(); err != nil {
		return entityChange{}, err
	}
	if !change.changed {
		return change, nil
	}
	if err := s.backend.persistEntity(ctx, candidate, collection, id, change); err != nil {
		return entityChange{}, err
	}
	// Never change a published map or nested value. Readers holding an older
	// document remain safe while this new snapshot is atomically installed.
	s.mu.Lock()
	s.value = candidate
	s.mu.Unlock()
	s.notifyObservers(Change[T]{Before: current, After: candidate, Collection: collection, ID: id})
	return change, nil
}
