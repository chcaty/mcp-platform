package database

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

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
