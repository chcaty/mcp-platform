package database

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type testItem struct {
	Name string `json:"name"`
}

type testDoc struct {
	Version int                 `json:"version"`
	Items   map[string]testItem `json:"items"`
}

func newTestDoc() testDoc {
	return testDoc{Version: 1, Items: map[string]testItem{}}
}

func TestFileDocStoreCreatesDefaultWhenMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "doc.json")
	store := NewFileDocStore(path, newTestDoc, nil)

	loaded, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if loaded.Version != 1 || len(loaded.Items) != 0 {
		t.Fatalf("unexpected default document: %+v", loaded)
	}
	if !store.Loaded() {
		t.Fatal("expected the store to report itself loaded")
	}
	// Load must not create the file: only a mutation persists.
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected no file to be written by Load, got %v", err)
	}
}

func TestFileDocStoreMutatePersistsAndReloads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "doc.json")
	store := NewFileDocStore(path, newTestDoc, nil)
	if _, err := store.Load(context.Background()); err != nil {
		t.Fatalf("load failed: %v", err)
	}

	updated, err := store.Mutate(context.Background(), func(doc *testDoc) error {
		doc.Items["weather"] = testItem{Name: "Weather"}
		return nil
	})
	if err != nil {
		t.Fatalf("mutate failed: %v", err)
	}
	if updated.Items["weather"].Name != "Weather" {
		t.Fatalf("unexpected mutated document: %+v", updated)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("expected the file to be written: %v", err)
	}
	var onDisk testDoc
	if err := json.Unmarshal(data, &onDisk); err != nil {
		t.Fatalf("persisted file is not valid JSON: %v", err)
	}
	if onDisk.Items["weather"].Name != "Weather" {
		t.Fatalf("unexpected persisted document: %+v", onDisk)
	}

	// A fresh store reads what was persisted.
	reloaded := NewFileDocStore(path, newTestDoc, nil)
	value, err := reloaded.Load(context.Background())
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if value.Items["weather"].Name != "Weather" {
		t.Fatalf("expected the persisted item, got %+v", value)
	}
}

func TestFileDocStoreMutateRequiresLoad(t *testing.T) {
	store := NewFileDocStore(filepath.Join(t.TempDir(), "doc.json"), newTestDoc, nil)
	if _, err := store.Mutate(context.Background(), func(*testDoc) error { return nil }); err == nil {
		t.Fatal("expected Mutate before Load to fail")
	}
}

// TestDocStoreGetAndMutateReturnCopies pins the guard the TypeScript store had:
// `get()` returned `structuredClone(this.value)` and `mutate()` returned
// `structuredClone(snapshot)`.
//
// Returning the live document instead lets any of the ~20 read paths change
// control-plane state in place — an edit that is never persisted, and one the
// next Mutate would race. ConfigStore.Get already returned a deep copy for the
// same reason.
func TestDocStoreGetAndMutateReturnCopies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "doc.json")
	store := NewFileDocStore(path, newTestDoc, nil)
	if _, err := store.Load(context.Background()); err != nil {
		t.Fatalf("load failed: %v", err)
	}

	if _, err := store.Mutate(context.Background(), func(doc *testDoc) error {
		doc.Items["weather"] = testItem{Name: "Weather"}
		return nil
	}); err != nil {
		t.Fatalf("mutate failed: %v", err)
	}

	// Editing what Get returned must not touch the store.
	fromGet := store.Get()
	fromGet.Items["weather"] = testItem{Name: "Edited"}
	fromGet.Items["injected"] = testItem{Name: "Injected"}
	if again := store.Get(); again.Items["weather"].Name != "Weather" || len(again.Items) != 1 {
		t.Fatalf("Get returned a live document: %+v", again)
	}

	// Nor may editing what Mutate returned.
	fromMutate, err := store.Mutate(context.Background(), func(doc *testDoc) error {
		doc.Version = 2
		return nil
	})
	if err != nil {
		t.Fatalf("mutate failed: %v", err)
	}
	fromMutate.Items["weather"] = testItem{Name: "Edited again"}
	if again := store.Get(); again.Items["weather"].Name != "Weather" || again.Version != 2 {
		t.Fatalf("Mutate returned a live document: %+v", again)
	}
}

func TestFileDocStoreMutateIsSerialised(t *testing.T) {
	path := filepath.Join(t.TempDir(), "doc.json")
	store := NewFileDocStore(path, newTestDoc, nil)
	if _, err := store.Load(context.Background()); err != nil {
		t.Fatalf("load failed: %v", err)
	}

	const writers = 16
	var wait sync.WaitGroup
	for i := 0; i < writers; i++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			_, err := store.Mutate(context.Background(), func(doc *testDoc) error {
				doc.Items[string(rune('a'+index))] = testItem{Name: "x"}
				return nil
			})
			if err != nil {
				t.Errorf("mutate failed: %v", err)
			}
		}(i)
	}
	wait.Wait()

	if got := len(store.Get().Items); got != writers {
		t.Fatalf("expected %d items to survive concurrent mutations, got %d", writers, got)
	}
}

func TestFileDocStoreMutatorErrorLeavesValueUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "doc.json")
	store := NewFileDocStore(path, newTestDoc, nil)
	if _, err := store.Load(context.Background()); err != nil {
		t.Fatalf("load failed: %v", err)
	}

	sentinel := os.ErrInvalid
	if _, err := store.Mutate(context.Background(), func(doc *testDoc) error {
		doc.Items["ghost"] = testItem{Name: "Ghost"}
		return sentinel
	}); err != sentinel {
		t.Fatalf("expected the mutator error to propagate, got %v", err)
	}
	if len(store.Get().Items) != 0 {
		t.Fatalf("a failed mutation must not be committed: %+v", store.Get())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a failed mutation must not write the file, got %v", err)
	}
}

func TestFileDocStoreNormalizeIsApplied(t *testing.T) {
	path := filepath.Join(t.TempDir(), "doc.json")
	if err := os.WriteFile(path, []byte(`{"version":0,"items":null}`), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	normalize := func(doc testDoc) testDoc {
		if doc.Version == 0 {
			doc.Version = 1
		}
		if doc.Items == nil {
			doc.Items = map[string]testItem{}
		}
		return doc
	}
	store := NewFileDocStore(path, newTestDoc, normalize)
	value, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if value.Version != 1 || value.Items == nil {
		t.Fatalf("expected normalization to be applied, got %+v", value)
	}
}

func TestCollectionEntitiesUsesFieldName(t *testing.T) {
	document := testDoc{Version: 1, Items: map[string]testItem{"a": {Name: "A"}}}
	entities, err := collectionEntities(&document, "Items")
	if err != nil {
		t.Fatalf("collectionEntities failed: %v", err)
	}
	if len(entities) != 1 || string(entities["a"]) != `{"name":"A"}` {
		t.Fatalf("unexpected entities: %v", entities)
	}
	if _, err := collectionEntities(&document, "Missing"); err == nil {
		t.Fatal("expected an unknown field to error")
	}
}

func TestSetCollectionEntitiesRoundTrips(t *testing.T) {
	var document testDoc
	if err := setCollectionEntities(&document, "Items", map[string]json.RawMessage{
		"a": json.RawMessage(`{"name":"A"}`),
	}); err != nil {
		t.Fatalf("setCollectionEntities failed: %v", err)
	}
	if document.Items["a"].Name != "A" {
		t.Fatalf("unexpected document: %+v", document)
	}
}

func TestCollectionEntitiesRejectsNonStringKeys(t *testing.T) {
	type invalidDocument struct {
		Items map[int]testItem
	}
	document := invalidDocument{Items: map[int]testItem{1: {Name: "A"}}}
	if _, err := collectionEntities(&document, "Items"); err == nil {
		t.Fatal("collection with non-string keys must be rejected")
	}
	if err := setCollectionEntities(&document, "Items", map[string]json.RawMessage{"1": json.RawMessage(`{"name":"A"}`)}); err == nil {
		t.Fatal("loading into non-string map must return an error instead of panicking")
	}
}

func TestCollectionEntitiesRejectsPrivateField(t *testing.T) {
	document := struct {
		items map[string]testItem
	}{items: map[string]testItem{"a": {Name: "A"}}}
	if _, err := collectionEntities(&document, "items"); err == nil {
		t.Fatal("private collection field must return an error instead of panicking")
	}
	if err := setCollectionEntities(&document, "items", nil); err == nil {
		t.Fatal("private collection field must not be mutated")
	}
}

// ---------------------------------------------------------------------------
// PgStateTable mapping
// ---------------------------------------------------------------------------

// TestPgStateTableFieldMapping pins how a PgStateTable maps a collection onto a
// table.
//
// PgStateTable.MapKey is the **Go field name** (state_store.go:32-38), not the
// JSON property name: collectionEntities/setCollectionEntities resolve it with
// reflect's FieldByName. The TypeScript original uses the JSON property name
// instead (pg-state-store.ts:12-15, `document[mapKey]`), so a migration must
// translate the value (e.g. "deployments" -> "Deployments"); the two names
// coincide only when the Go field happens to be lowercase, which it never is for
// exported fields. The struct documents this, so it is a difference to be aware
// of rather than a bug.
func TestPgStateTableFieldMapping(t *testing.T) {
	table := PgStateTable{Table: "mcp_platform.deployments", MapKey: "Items"}
	if table.Table != "mcp_platform.deployments" || table.MapKey != "Items" {
		t.Fatalf("PgStateTable does not carry its fields: %+v", table)
	}

	document := testDoc{Version: 1, Items: map[string]testItem{"a": {Name: "A"}}}

	entities, err := collectionEntities(&document, table.MapKey)
	if err != nil {
		t.Fatalf("collectionEntities(%q) failed: %v", table.MapKey, err)
	}
	if len(entities) != 1 || string(entities["a"]) != `{"name":"A"}` {
		t.Fatalf("unexpected entities: %v", entities)
	}

	// The JSON property name is not a valid MapKey for the Go implementation.
	if _, err := collectionEntities(&document, "items"); err == nil {
		t.Error("collectionEntities accepted the JSON property name; MapKey semantics changed")
	}

	// A MapKey that does not exist must fail loudly rather than persist nothing.
	broken := PgStateTable{Table: "mcp_platform.deployments", MapKey: "Missing"}
	if _, err := collectionEntities(&document, broken.MapKey); err == nil {
		t.Error("an unknown MapKey must be an error")
	}
}

// ---------------------------------------------------------------------------
// PostgreSQL-backed DocStore
// ---------------------------------------------------------------------------

func newFakePgDocStore(t *testing.T, fake *fakePG, seedFile string, normalize func(testDoc) testDoc) *DocStore[testDoc] {
	t.Helper()
	return NewPgDocStore[testDoc](fake.pool(t),
		[]PgStateTable{{Table: "mcp_platform.deployments", MapKey: "Items"}},
		seedFile, newTestDoc, normalize)
}

func TestPgDocStoreLoadMapsRowsToEntities(t *testing.T) {
	fake := newFakePG()
	fake.seed("mcp_platform.deployments", "weather", []byte(`{"name":"Weather"}`))
	fake.seed("mcp_platform.deployments", "github", []byte(`{"name":"GitHub"}`))
	store := newFakePgDocStore(t, fake, "", nil)

	document, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !store.Loaded() {
		t.Error("Load did not mark the store as loaded")
	}
	if len(document.Items) != 2 {
		t.Fatalf("expected 2 entities, got %+v", document.Items)
	}
	if document.Items["weather"].Name != "Weather" || document.Items["github"].Name != "GitHub" {
		t.Errorf("entities were not mapped by id: %+v", document.Items)
	}

	// A second Load is served from memory: no additional query.
	queriesBefore := len(fake.recorded())
	if _, err := store.Load(context.Background()); err != nil {
		t.Fatalf("second Load: %v", err)
	}
	if got := len(fake.recorded()); got != queriesBefore {
		t.Errorf("a second Load re-queried the database (%d -> %d statements)", queriesBefore, got)
	}

	// Get() reflects what Load produced.
	if store.Get().Items["weather"].Name != "Weather" {
		t.Errorf("Get() does not match Load: %+v", store.Get())
	}
}

// TestPgDocStoreLoadNormalizesAndUsesEveryTable covers the normalize hook and
// the one-SELECT-per-configured-table contract.
func TestPgDocStoreLoadNormalizesAndUsesEveryTable(t *testing.T) {
	fake := newFakePG()
	fake.seed("mcp_platform.deployments", "weather", []byte(`{"name":"Weather"}`))
	normalize := func(document testDoc) testDoc {
		if document.Version == 0 {
			document.Version = 1
		}
		if document.Items == nil {
			document.Items = map[string]testItem{}
		}
		return document
	}
	store := NewPgDocStore[testDoc](fake.pool(t), []PgStateTable{
		{Table: "mcp_platform.deployments", MapKey: "Items"},
		{Table: "mcp_platform.builds", MapKey: "Items"},
	}, "", newTestDoc, normalize)

	document, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if document.Version != 1 || document.Items == nil {
		t.Errorf("normalize was not applied: %+v", document)
	}

	selects := 0
	for _, query := range fake.recorded() {
		lower := strings.ToLower(strings.Join(strings.Fields(query), " "))
		if strings.HasPrefix(lower, "select id, payload from mcp_platform.deployments") {
			selects++
		}
		if strings.HasPrefix(lower, "select id, payload from mcp_platform.builds") {
			selects++
		}
	}
	if selects != 2 {
		t.Errorf("expected one SELECT per configured table, got %d: %v", selects, fake.recorded())
	}

	// A table whose MapKey does not exist on the document is a load error, not a
	// silent empty document.
	broken := NewPgDocStore[testDoc](fake.pool(t),
		[]PgStateTable{{Table: "mcp_platform.deployments", MapKey: "Nope"}}, "", newTestDoc, nil)
	if _, err := broken.Load(context.Background()); err == nil {
		t.Error("expected an unknown MapKey to fail the load")
	}
}

// TestPgDocStoreSeedsFromFileOnlyWhenEmpty covers the legacy import path
// (state_store.go:163-177, pg-state-store.ts:67-80).
func TestPgDocStoreSeedsFromFileOnlyWhenEmpty(t *testing.T) {
	directory := t.TempDir()
	seedFile := filepath.Join(directory, "deployments.json")
	if err := os.WriteFile(seedFile, []byte(`{"version":1,"items":{"weather":{"name":"Weather"}}}`), 0o600); err != nil {
		t.Fatalf("write seed file: %v", err)
	}

	fake := newFakePG()
	store := newFakePgDocStore(t, fake, seedFile, nil)
	document, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("Load with a seed file: %v", err)
	}
	if document.Items["weather"].Name != "Weather" {
		t.Fatalf("seed file was not imported: %+v", document)
	}

	// The import persisted every entity.
	fake.mu.Lock()
	persisted := len(fake.tables["mcp_platform.deployments"])
	fake.mu.Unlock()
	if persisted != 1 {
		t.Errorf("expected the seed import to persist 1 entity, got %d", persisted)
	}
	inserts := 0
	for _, query := range fake.recorded() {
		if strings.Contains(strings.ToLower(query), "insert into mcp_platform.deployments") {
			inserts++
		}
	}
	if inserts != 1 {
		t.Errorf("expected 1 insert during the seed import, got %d", inserts)
	}

	// Once the table has a row the seed file is ignored: change it and reload.
	if err := os.WriteFile(seedFile, []byte(`{"version":1,"items":{"stale":{"name":"Stale"}}}`), 0o600); err != nil {
		t.Fatalf("rewrite seed file: %v", err)
	}
	reloaded := newFakePgDocStore(t, fake, seedFile, nil)
	document, err = reloaded.Load(context.Background())
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, present := document.Items["stale"]; present {
		t.Error("the seed file was re-imported even though the table was not empty")
	}
	if document.Items["weather"].Name != "Weather" {
		t.Errorf("the database row was not used: %+v", document.Items)
	}

	// A missing seed file is not an error.
	empty := newFakePG()
	missing := newFakePgDocStore(t, empty, filepath.Join(directory, "absent.json"), nil)
	if _, err := missing.Load(context.Background()); err != nil {
		t.Fatalf("a missing seed file must not fail the load: %v", err)
	}
}

func TestPgDocStoreDoesNotIgnoreUnreadableSeed(t *testing.T) {
	seedPath := t.TempDir() // Reading a directory as a JSON file must fail.
	store := newFakePgDocStore(t, newFakePG(), seedPath, nil)
	if _, err := store.Load(context.Background()); err == nil || !strings.Contains(err.Error(), "seed") {
		t.Fatalf("Load() error = %v, want seed read error", err)
	}
	if store.Loaded() {
		t.Fatal("failed seed load marked the store as loaded")
	}
}

// TestPgDocStoreMutatePersistsOnlyChangedEntities covers the entity-level delta
// contract: only added/changed entities are upserted, only removed entities are
// deleted, and an untouched entity is not rewritten at all.
func TestPgDocStoreMutatePersistsOnlyChangedEntities(t *testing.T) {
	fake := newFakePG()
	fake.seed("mcp_platform.deployments", "changed", []byte(`{"name":"Before"}`))
	fake.seed("mcp_platform.deployments", "removed", []byte(`{"name":"Removed"}`))
	fake.seed("mcp_platform.deployments", "untouched", []byte(`{"name":"Untouched"}`))
	store := newFakePgDocStore(t, fake, "", nil)
	if _, err := store.Load(context.Background()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	marker := len(fake.recorded())

	updated, err := store.Mutate(context.Background(), func(document *testDoc) error {
		document.Items["changed"] = testItem{Name: "After"}
		document.Items["added"] = testItem{Name: "Added"}
		delete(document.Items, "removed")
		return nil
	})
	if err != nil {
		t.Fatalf("Mutate: %v", err)
	}
	if updated.Items["changed"].Name != "After" || updated.Items["added"].Name != "Added" {
		t.Fatalf("unexpected mutated document: %+v", updated)
	}
	if _, present := updated.Items["removed"]; present {
		t.Error("the deleted entity is still in the document")
	}

	var inserts, deletes []string
	for _, query := range fake.recorded()[marker:] {
		normalized := strings.Join(strings.Fields(query), " ")
		lower := strings.ToLower(normalized)
		switch {
		case strings.HasPrefix(lower, "insert into mcp_platform.deployments"):
			inserts = append(inserts, normalized)
		case strings.HasPrefix(lower, "delete from mcp_platform.deployments"):
			deletes = append(deletes, normalized)
		}
	}

	if len(inserts) != 2 {
		t.Errorf("expected 2 upserts (changed + added), got %d: %v", len(inserts), inserts)
	}
	for _, query := range inserts {
		if strings.Contains(query, "'untouched'") {
			t.Errorf("an unchanged entity was rewritten: %q", query)
		}
	}
	if len(deletes) != 1 || !strings.Contains(deletes[0], "'removed'") {
		t.Errorf("expected exactly one delete for 'removed', got %v", deletes)
	}

	// The delta landed in the database and not just in memory.
	fake.mu.Lock()
	rows := fake.tables["mcp_platform.deployments"]
	fake.mu.Unlock()
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rows))
	}
	if string(rows["changed"]) != `{"name":"After"}` {
		t.Errorf("changed row was not updated: %s", rows["changed"])
	}
	if _, present := rows["removed"]; present {
		t.Error("removed row is still in the table")
	}

	// Persisting the same document again must be a no-op (nothing changed).
	marker = len(fake.recorded())
	if _, err := store.Mutate(context.Background(), func(*testDoc) error { return nil }); err != nil {
		t.Fatalf("no-op Mutate: %v", err)
	}
	for _, query := range fake.recorded()[marker:] {
		normalized := strings.Join(strings.Fields(query), " ")
		lower := strings.ToLower(normalized)
		if strings.HasPrefix(lower, "insert into mcp_platform.deployments") ||
			strings.HasPrefix(lower, "delete from mcp_platform.deployments") {
			t.Errorf("a no-op mutation rewrote rows: %q", normalized)
		}
	}
}

// TestPgDocStoreMutateRunsInATransaction and rolls back on a failed mutator.
func TestPgDocStoreMutateRunsInATransaction(t *testing.T) {
	fake := newFakePG()
	fake.seed("mcp_platform.deployments", "weather", []byte(`{"name":"Weather"}`))
	store := newFakePgDocStore(t, fake, "", nil)
	if _, err := store.Load(context.Background()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	marker := len(fake.recorded())

	if _, err := store.Mutate(context.Background(), func(document *testDoc) error {
		document.Items["added"] = testItem{Name: "Added"}
		return nil
	}); err != nil {
		t.Fatalf("Mutate: %v", err)
	}

	statements := fake.recorded()[marker:]
	if len(statements) == 0 || strings.ToLower(strings.TrimSpace(statements[0])) != "begin" {
		t.Errorf("the mutation did not open a transaction: %v", statements)
	}
	last := strings.ToLower(strings.TrimSpace(statements[len(statements)-1]))
	if last != "commit" {
		t.Errorf("the mutation did not commit: %v", statements)
	}

	// A failing mutator must not write anything and must not change the value.
	marker = len(fake.recorded())
	sentinel := errors.New("mutator failed")
	if _, err := store.Mutate(context.Background(), func(document *testDoc) error {
		document.Items["ghost"] = testItem{Name: "Ghost"}
		return sentinel
	}); !errors.Is(err, sentinel) {
		t.Fatalf("expected the mutator error to propagate, got %v", err)
	}
	for _, query := range fake.recorded()[marker:] {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(query)), "insert") {
			t.Errorf("a failed mutation wrote to the database: %q", query)
		}
	}
	if _, present := store.Get().Items["ghost"]; present {
		t.Error("a failed mutation changed the in-memory document")
	}
}

// TestPgDocStoreMutateRequiresLoad mirrors the TS contract
// (pg-state-store.ts:100): Mutate before Load is an error, and it must not touch
// the database.
func TestPgDocStoreMutateRequiresLoad(t *testing.T) {
	fake := newFakePG()
	store := newFakePgDocStore(t, fake, "", nil)

	if _, err := store.Mutate(context.Background(), func(*testDoc) error { return nil }); err == nil {
		t.Fatal("expected Mutate before Load to fail")
	}
	if queries := fake.recorded(); len(queries) != 0 {
		t.Errorf("Mutate before Load touched the database: %v", queries)
	}
}

// TestPgDocStoreLoadPropagatesDatabaseErrors ensures a failing backend is
// reported rather than silently producing an empty document.
func TestPgDocStoreLoadPropagatesDatabaseErrors(t *testing.T) {
	fake := newFakePG()
	fake.mu.Lock()
	fake.fail = errors.New("injected database failure")
	fake.mu.Unlock()
	store := newFakePgDocStore(t, fake, "", nil)

	if _, err := store.Load(context.Background()); err == nil {
		t.Fatal("expected Load to fail when the database fails")
	}
	if store.Loaded() {
		t.Error("a failed Load must not mark the store as loaded")
	}
}

// TestGetIsNotBlockedByAnInFlightMutation pins the lock scope: writers are
// serialised against each other, but a reader must not wait behind a mutator —
// or behind the database transaction that follows it.
//
// The mutation used to hold the store's value lock for its whole
// clone → mutate → persist sequence, so every Get() in the control plane (most API
// handlers) waited for a transaction it has nothing to do with.
func TestGetIsNotBlockedByAnInFlightMutation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "doc.json")
	store := NewFileDocStore(path, newTestDoc, nil)
	if _, err := store.Load(context.Background()); err != nil {
		t.Fatalf("load failed: %v", err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	mutationDone := make(chan struct{})
	go func() {
		defer close(mutationDone)
		if _, err := store.Mutate(context.Background(), func(doc *testDoc) error {
			close(entered)
			<-release
			doc.Items["written"] = testItem{Name: "after"}
			return nil
		}); err != nil {
			t.Errorf("mutate failed: %v", err)
		}
	}()

	<-entered
	// The mutator is parked inside Mutate: a reader must still be served.
	read := make(chan string, 1)
	go func() { read <- store.Get().Items["written"].Name }()
	select {
	case value := <-read:
		if value != "" {
			t.Fatalf("Get returned the uncommitted value %q", value)
		}
	case <-time.After(2 * time.Second):
		close(release)
		<-mutationDone
		t.Fatal("Get blocked behind an in-flight mutation")
	}

	close(release)
	<-mutationDone

	if got := store.Get().Items["written"].Name; got != "after" {
		t.Fatalf("committed value = %q, want the mutation to have been published", got)
	}
}

// uncloneableDoc is a document the JSON round-trip deepClone cannot copy once a
// mutator parks a channel in Broken. Broken is `any` (and nil by default) so the
// document is clonable until a mutation makes it otherwise — which is exactly the
// "a value the JSON clone cannot represent" case.
type uncloneableDoc struct {
	Version int `json:"version"`
	Broken  any `json:"broken,omitempty"`
}

// TestDocStoreCloneFailureNeverReturnsTheLiveDocument pins the failure paths of
// Get and Mutate.
//
// Both used to fall back to the live document when the deep copy failed, which is
// the aliasing the copy exists to prevent: a caller editing the returned value
// would change published control-plane state without persisting it. They now
// report the zero value instead — Mutate with a wrapped error, Get with a log,
// because the StateStore contract gives Get no error channel.
func TestDocStoreCloneFailureNeverReturnsTheLiveDocument(t *testing.T) {
	create := func() uncloneableDoc { return uncloneableDoc{Version: 1} }
	// An empty path keeps the file backend out of the way; the detached
	// publication copy must still validate the candidate before it becomes live.
	store := NewFileDocStore[uncloneableDoc]("", create, nil)
	if _, err := store.Load(context.Background()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := store.Get(); got.Version != 1 || got.Broken != nil {
		t.Fatalf("Get() = %+v, want a copy of the loaded document", got)
	}

	value, err := store.Mutate(context.Background(), func(doc *uncloneableDoc) error {
		doc.Broken = make(chan string)
		return nil
	})
	if err == nil {
		t.Fatal("Mutate() = nil error, want the failed candidate copy to be reported")
	}
	if value.Broken != nil || value.Version != 0 {
		t.Fatalf("Mutate() returned %+v, want the zero value rather than the live document", value)
	}

	// Copy failure must leave the previous valid state published.
	if got := store.Get(); got.Broken != nil || got.Version != 1 {
		t.Fatalf("Get() returned %+v, want the unchanged valid document", got)
	}
}
