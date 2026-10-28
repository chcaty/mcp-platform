// Package document persists detached state documents to atomic JSON files or PostgreSQL entity tables.
package document

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/manager/internal/foundation/jsonvalue"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
	"golang.org/x/sync/semaphore"
)

// Table maps one state-document collection to one PostgreSQL table.
type Table struct {
	// Table is the schema-qualified table name, e.g. "mcp_platform.deployments".
	Table string
	// MapKey is the Go field name of the map[string]Entity field that holds the
	// collection, e.g. "Deployments".
	MapKey string
}

// Store is the shared implementation of state.Store. It is backed either by a
// JSON file (local mode) or by PostgreSQL entity tables, matching the TS
// Store / PgStateStore pair.
type Store[T any] struct {
	// mu guards value and loaded. It is held only long enough to read or replace
	// the value, never across file or database I/O: Get() serves most control-plane
	// reads, and holding it across a transaction blocked all of them.
	mu sync.RWMutex
	// writeGate serialises writers without keeping canceled requests waiting
	// behind another operation's clone → mutate → persist sequence.
	writeGate *semaphore.Weighted
	value     T
	loaded    bool
	// observers are internal commit hooks, serialized by writeGate.
	observers    map[uint64]func(statestore.Change[T])
	nextObserver uint64
	normalize    func(T) T
	backend      documentBackend[T]
}

type documentBackend[T any] interface {
	load(context.Context) (T, error)
	persist(context.Context, T, T) error
	validateCollection(string) error
	persistEntity(context.Context, T, string, string, statestore.EntityChange) error
}

// NewFile creates a JSON-file-backed document store.
func NewFile[T any](path string, createDefault func() T, normalize func(T) T) *Store[T] {
	if normalize == nil {
		normalize = func(v T) T { return v }
	}
	return &Store[T]{backend: &fileDocumentBackend[T]{path: path, create: createDefault}, normalize: normalize, writeGate: semaphore.NewWeighted(1)}
}

// NewPostgres creates a PostgreSQL-backed document store. One row is written
// per entity so a document round-trips byte-for-byte, and writes are
// entity-level deltas rather than whole-table rewrites.
func NewPostgres[T any](pool *pgxpool.Pool, tables []Table, seedFile string, createDefault func() T, normalize func(T) T) *Store[T] {
	if normalize == nil {
		normalize = func(v T) T { return v }
	}
	return &Store[T]{backend: &pgDocumentBackend[T]{pool: pool, tables: tables, seedFile: seedFile, create: createDefault, normalize: normalize}, normalize: normalize, writeGate: semaphore.NewWeighted(1)}
}

// Load reads the document once.
func (s *Store[T]) Load(ctx context.Context) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	s.mu.RLock()
	if s.loaded {
		value := s.value
		s.mu.RUnlock()
		return deepClone(value)
	}
	s.mu.RUnlock()

	// Loading reads a file or queries PostgreSQL: only the writer lock is held, so
	// a reader never waits behind the I/O.
	if err := s.writeGate.Acquire(ctx, 1); err != nil {
		return zero, err
	}
	defer s.writeGate.Release(1)
	s.mu.RLock()
	if s.loaded {
		value := s.value
		s.mu.RUnlock()
		return deepClone(value)
	}
	s.mu.RUnlock()

	document, err := s.backend.load(ctx)
	if err != nil {
		return zero, err
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}

	normalized := s.normalize(document)
	// create/normalize can retain their input; publish a separate snapshot.
	published, err := deepClone(normalized)
	if err != nil {
		return document, fmt.Errorf("copy loaded document: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	s.mu.Lock()
	s.value = published
	s.loaded = true
	s.mu.Unlock()
	return normalized, nil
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
// Get has no error channel (the state.Store contract is `Get() T`), so the failure
// is logged.
func (s *Store[T]) Get() T {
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
func (s *Store[T]) Loaded() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loaded
}

// Mutate applies mutator to a deep copy of the document and persists the result.
//
// Writers are serialised by writeGate, so two concurrent callers cannot interleave
// their clone → mutate → persist sequence. The value lock (mu) is held only while
// reading the current value and while publishing the new one: a database
// transaction or a file write must not block every reader of the control plane,
// and Get() is on the hot path of most API handlers.
func (s *Store[T]) Mutate(ctx context.Context, mutator func(*T) error) (T, error) {
	var zero T
	if err := s.writeGate.Acquire(ctx, 1); err != nil {
		return zero, err
	}
	defer s.writeGate.Release(1)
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
	if err := s.backend.persist(ctx, current, published); err != nil {
		return zero, err
	}
	s.mu.Lock()
	s.value = published
	s.mu.Unlock()
	if len(s.observers) > 0 && !reflect.DeepEqual(current, published) {
		s.notifyObservers(statestore.Change[T]{Before: current, After: published})
	}
	return snapshot, nil
}

func deepClone[T any](value T) (T, error) {
	return jsonvalue.Clone(value)
}
