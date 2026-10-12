package database

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mcp-platform/manager/internal/platform"
)

// StateStore is the storage contract used by every control-plane manager.
// Mirrors the TS StateStore<T> in the removed apps/manager/src/state-store.ts: a
// whole-document in-memory value, a serialised mutate that persists the result.
type StateStore[T any] interface {
	// Load reads the document once and returns a detached, normalized snapshot.
	Load(ctx context.Context) (T, error)
	// Get returns a deep copy of the current value; Load must have been called.
	Get() T
	// Mutate applies a mutation to the in-memory document and persists it.
	// Mutations to a given store run serially, so concurrent callers cannot
	// interleave writes. Callback inputs and results are detached from live state.
	// Clone/persistence failure leaves the published document unchanged and
	// returns the zero value; no error path exposes the live document.
	Mutate(ctx context.Context, mutator func(*T) error) (T, error)
	// Loaded reports whether Load has completed.
	Loaded() bool
}

// PgStateTable maps one state-document collection to one PostgreSQL table.
type PgStateTable struct {
	// Table is the schema-qualified table name, e.g. "mcp_platform.deployments".
	Table string
	// MapKey is the Go field name of the map[string]Entity field that holds the
	// collection, e.g. "Deployments".
	MapKey string
}

// DocStore is the shared implementation of StateStore. It is backed either by a
// JSON file (local mode) or by PostgreSQL entity tables, matching the TS
// DocStore / PgStateStore pair.
type DocStore[T any] struct {
	// mu guards value and loaded. It is held only long enough to read or replace
	// the value, never across file or database I/O: Get() serves most control-plane
	// reads, and holding it across a transaction blocked all of them.
	mu sync.RWMutex
	// writeMu serialises writers (Load and Mutate) so two mutations cannot
	// interleave their clone → mutate → persist sequence.
	writeMu   sync.Mutex
	value     T
	loaded    bool
	create    func() T
	normalize func(T) T

	// File backend.
	path string

	// PostgreSQL backend.
	pool     *pgxpool.Pool
	tables   []PgStateTable
	seedFile string
}

// NewFileDocStore creates a JSON-file-backed document store.
func NewFileDocStore[T any](path string, createDefault func() T, normalize func(T) T) *DocStore[T] {
	if normalize == nil {
		normalize = func(v T) T { return v }
	}
	return &DocStore[T]{path: path, create: createDefault, normalize: normalize}
}

// NewPgDocStore creates a PostgreSQL-backed document store. One row is written
// per entity so a document round-trips byte-for-byte, and writes are
// entity-level deltas rather than whole-table rewrites.
func NewPgDocStore[T any](pool *pgxpool.Pool, tables []PgStateTable, seedFile string, createDefault func() T, normalize func(T) T) *DocStore[T] {
	if normalize == nil {
		normalize = func(v T) T { return v }
	}
	return &DocStore[T]{pool: pool, tables: tables, seedFile: seedFile, create: createDefault, normalize: normalize}
}

// Load reads the document once.
func (s *DocStore[T]) Load(ctx context.Context) (T, error) {
	s.mu.RLock()
	if s.loaded {
		value := s.value
		s.mu.RUnlock()
		return deepClone(value)
	}
	s.mu.RUnlock()

	// Loading reads a file or queries PostgreSQL: only the writer lock is held, so
	// a reader never waits behind the I/O.
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.RLock()
	if s.loaded {
		value := s.value
		s.mu.RUnlock()
		return deepClone(value)
	}
	s.mu.RUnlock()

	var document T
	if s.pool != nil {
		loaded, err := s.loadFromPg(ctx)
		if err != nil {
			return document, err
		}
		document = loaded
	} else {
		loaded, err := s.loadFromFile()
		if err != nil {
			return document, err
		}
		document = loaded
	}

	normalized := s.normalize(document)
	// create/normalize can retain their input; publish a separate snapshot.
	published, err := deepClone(normalized)
	if err != nil {
		return document, fmt.Errorf("copy loaded document: %w", err)
	}
	s.mu.Lock()
	s.value = published
	s.loaded = true
	s.mu.Unlock()
	return normalized, nil
}

func (s *DocStore[T]) loadFromFile() (T, error) {
	var document T
	if s.path == "" {
		return s.create(), nil
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return s.create(), nil
		}
		return document, err
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return document, err
	}
	return document, nil
}

func (s *DocStore[T]) loadFromPg(ctx context.Context) (T, error) {
	document := s.create()
	pointer := any(&document)
	foundAnyRow := false

	for _, table := range s.tables {
		rows, err := s.pool.Query(ctx, fmt.Sprintf("SELECT id, payload FROM %s", table.Table))
		if err != nil {
			return document, fmt.Errorf("load %s: %w", table.Table, err)
		}
		entities := make(map[string]json.RawMessage)
		for rows.Next() {
			var id string
			var payload []byte
			if err := rows.Scan(&id, &payload); err != nil {
				rows.Close()
				return document, err
			}
			entities[id] = payload
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return document, err
		}
		if len(entities) > 0 {
			foundAnyRow = true
		}
		if err := setCollectionEntities(pointer, table.MapKey, entities); err != nil {
			return document, err
		}
	}

	if !foundAnyRow && s.seedFile != "" {
		// Legacy JSON file present but database empty: import once.
		data, err := os.ReadFile(s.seedFile)
		if err == nil {
			var parsed T
			if err := json.Unmarshal(data, &parsed); err != nil {
				return document, err
			}
			normalized := s.normalize(parsed)
			if err := s.persistDocument(ctx, any(&normalized), map[string]map[string]json.RawMessage{}); err != nil {
				return document, err
			}
			return normalized, nil
		} else if !os.IsNotExist(err) {
			return document, fmt.Errorf("read legacy state seed %s: %w", s.seedFile, err)
		}
	}
	return document, nil
}

// Get returns a deep copy of the current value. Load must have been called first.
//
// The copy is deliberate, and matches both ConfigStore.Get and the TypeScript
// store (`get() { return structuredClone(this.value) }`): a read path that edits
// the returned document in place would change control-plane state without ever
// writing it back, and would race the next Mutate. The clone runs outside the
// lock so JSON work never blocks a reader.
//
// A value the JSON clone cannot represent is reported and answered with the zero
// value, never with the live document: handing out the live value on the failure
// path would reintroduce exactly the aliasing the copy exists to prevent, and a
// caller that edited it would change control-plane state without persisting it.
// Get has no error channel (the StateStore contract is `Get() T`), so the failure
// is logged.
func (s *DocStore[T]) Get() T {
	s.mu.RLock()
	value := s.value
	s.mu.RUnlock()
	clone, err := deepClone(value)
	if err != nil {
		var zero T
		slog.Error("state document could not be deep-copied; returning the zero value rather than the live document",
			"error", err)
		return zero
	}
	return clone
}

// Loaded reports whether Load has completed.
func (s *DocStore[T]) Loaded() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loaded
}

// Mutate applies mutator to a deep copy of the document and persists the result.
//
// Writers are serialised by writeMu, so two concurrent callers cannot interleave
// their clone → mutate → persist sequence. The value lock (mu) is held only while
// reading the current value and while publishing the new one: a database
// transaction or a file write must not block every reader of the control plane,
// and Get() is on the hot path of most API handlers.
func (s *DocStore[T]) Mutate(ctx context.Context, mutator func(*T) error) (T, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	s.mu.RLock()
	current, loaded := s.value, s.loaded
	s.mu.RUnlock()
	if !loaded {
		return zero, fmt.Errorf("DocStore.Load() must be called before Mutate()")
	}
	snapshot, err := deepClone(current)
	if err != nil {
		return zero, err
	}
	if err := mutator(&snapshot); err != nil {
		return zero, err
	}
	// The second clone used to happen after publication. Prepare it first so a
	// callback retaining snapshot cannot later modify live state, and a clone
	// failure cannot leave an unrepresentable candidate published.
	published, err := deepClone(snapshot)
	if err != nil {
		return zero, fmt.Errorf("copy candidate document: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if s.pool != nil {
		previous, err := s.collections(any(&current))
		if err != nil {
			return zero, err
		}
		if err := s.persistDocument(ctx, any(&published), previous); err != nil {
			return zero, err
		}
	} else if err := s.writeFile(published); err != nil {
		return zero, err
	}
	s.mu.Lock()
	s.value = published
	s.mu.Unlock()
	return snapshot, nil
}

func (s *DocStore[T]) writeFile(value T) error {
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temporary := fmt.Sprintf("%s.%d.tmp", s.path, os.Getpid())
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, s.path)
}

// persistDocument upserts the entities whose value changed and deletes the ones
// that disappeared, all in one transaction.
func (s *DocStore[T]) persistDocument(ctx context.Context, document any, previous map[string]map[string]json.RawMessage) error {
	after, err := s.collections(document)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, table := range s.tables {
		before := previous[table.MapKey]
		current := after[table.MapKey]
		for id, payload := range current {
			if existing, ok := before[id]; ok && string(existing) == string(payload) {
				continue
			}
			if _, err := tx.Exec(ctx, fmt.Sprintf(
				`INSERT INTO %s (id, payload, updated_at) VALUES ($1, $2, now())
				 ON CONFLICT (id) DO UPDATE SET payload = EXCLUDED.payload, updated_at = now()`, table.Table),
				id, payload); err != nil {
				return err
			}
		}
		for id := range before {
			if _, ok := current[id]; ok {
				continue
			}
			if _, err := tx.Exec(ctx, fmt.Sprintf("DELETE FROM %s WHERE id = $1", table.Table), id); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

func (s *DocStore[T]) collections(document any) (map[string]map[string]json.RawMessage, error) {
	result := make(map[string]map[string]json.RawMessage, len(s.tables))
	for _, table := range s.tables {
		entities, err := collectionEntities(document, table.MapKey)
		if err != nil {
			return nil, err
		}
		result[table.MapKey] = entities
	}
	return result, nil
}

// --- reflection helpers ---

func collectionEntities(document any, mapKey string) (map[string]json.RawMessage, error) {
	value := reflect.ValueOf(document)
	if value.Kind() == reflect.Pointer {
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return nil, fmt.Errorf("document is not a struct")
	}
	field := value.FieldByName(mapKey)
	if !field.IsValid() {
		return nil, fmt.Errorf("document has no field %s", mapKey)
	}
	if field.Kind() != reflect.Map {
		return nil, fmt.Errorf("field %s is not a map", mapKey)
	}
	result := make(map[string]json.RawMessage, field.Len())
	iterator := field.MapRange()
	for iterator.Next() {
		raw, err := json.Marshal(iterator.Value().Interface())
		if err != nil {
			return nil, err
		}
		result[fmt.Sprint(iterator.Key().Interface())] = raw
	}
	return result, nil
}

func setCollectionEntities(document any, mapKey string, entities map[string]json.RawMessage) error {
	value := reflect.ValueOf(document)
	if value.Kind() != reflect.Pointer || value.Elem().Kind() != reflect.Struct {
		return fmt.Errorf("document must be a pointer to struct")
	}
	field := value.Elem().FieldByName(mapKey)
	if !field.IsValid() {
		return fmt.Errorf("document has no field %s", mapKey)
	}
	if field.Kind() != reflect.Map {
		return fmt.Errorf("field %s is not a map", mapKey)
	}
	if field.IsNil() {
		field.Set(reflect.MakeMap(field.Type()))
	}
	elementType := field.Type().Elem()
	for id, raw := range entities {
		element := reflect.New(elementType)
		if err := json.Unmarshal(raw, element.Interface()); err != nil {
			return err
		}
		field.SetMapIndex(reflect.ValueOf(id), element.Elem())
	}
	return nil
}

func deepClone[T any](value T) (T, error) {
	return platform.DeepClone(value)
}
