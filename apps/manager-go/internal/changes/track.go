package changes

import (
	"reflect"

	"github.com/mcp-platform/manager/internal/database"
)

// Track owns a lightweight commit index for a manager's store lifetime. An
// entity write examines one record; bulk recovery/catalog writes compare their
// selected maps. Only scopes are retained, never records or credentials.
func Track[T, E any](store database.StateStore[T], collection string, records func(T) map[string]E, scope func(string, E) Scope) *Index {
	index := &Index{}
	_, index.available = database.ObserveChanges(store, func(change database.Change[T]) {
		if change.Collection != "" && collection != "" && change.Collection != collection {
			return
		}
		before, after := records(change.Before), records(change.After)
		notify := func(id string) {
			previous, wasPresent := before[id]
			current, present := after[id]
			if wasPresent == present && reflect.DeepEqual(previous, current) {
				return
			}
			var scopes []Scope
			if wasPresent {
				scopes = append(scopes, scope(id, previous))
			}
			if present {
				scopes = append(scopes, scope(id, current))
			}
			index.notify(scopes...)
		}
		if change.Collection != "" && collection != "" {
			notify(change.ID)
			return
		}
		for id := range before {
			notify(id)
		}
		for id := range after {
			if _, exists := before[id]; !exists {
				notify(id)
			}
		}
	})
	return index
}
