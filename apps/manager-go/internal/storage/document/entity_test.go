package document

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

type entityTestItem struct {
	Name   string              `json:"name"`
	Count  int                 `json:"count"`
	Nested map[string][]string `json:"nested,omitempty"`
}
type entityTestDoc struct {
	Version int                       `json:"version"`
	Items   map[string]entityTestItem `json:"items"`
	Other   map[string]entityTestItem `json:"other"`
}

func entityTestDefault() entityTestDoc {
	return entityTestDoc{Version: 1, Items: map[string]entityTestItem{"existing": {Name: "original", Nested: map[string][]string{"key": {"original"}}}}, Other: map[string]entityTestItem{"other": {Name: "unrelated"}}}
}
func newEntityTestStore(path string) *Store[entityTestDoc] {
	return NewFile(path, entityTestDefault, nil)
}
func updateEntityTestItem(ctx context.Context, store statestore.Store[entityTestDoc], id string, mutate func(*entityTestItem) (*entityTestItem, error)) (*entityTestItem, error) {
	return statestore.MutateEntity(ctx, store, "Items", id, mutate)
}

func TestMutateEntityDetachesEveryBoundary(t *testing.T) {
	ctx := context.Background()
	store := newEntityTestStore("")
	loaded, err := store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	loaded.Items["existing"].Nested["key"][0] = "load mutation"
	again, err := store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	again.Items["existing"].Nested["key"][0] = "second load mutation"
	store.mu.RLock()
	olderPublished := store.value
	store.mu.RUnlock()
	var retained *entityTestItem
	supplied := map[string][]string{"key": {"next"}}
	result, err := updateEntityTestItem(ctx, store, "existing", func(current *entityTestItem) (*entityTestItem, error) {
		if current.Name != "original" || current.Nested["key"][0] != "original" {
			t.Fatalf("Load escaped into live state: %+v", current)
		}
		retained = current
		current.Name = "next"
		current.Nested = supplied
		return current, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	retained.Name = "callback changed"
	retained.Nested["key"][0] = "retained callback changed"
	supplied["key"][0] = "borrowed input changed"
	result.Name = "result changed"
	result.Nested["key"][0] = "result nested changed"
	got := store.Get()
	if got.Items["existing"].Name != "next" || got.Items["existing"].Nested["key"][0] != "next" {
		t.Fatalf("entity alias escaped: %+v", got)
	}
	if olderPublished.Items["existing"].Name != "original" || olderPublished.Items["existing"].Nested["key"][0] != "original" {
		t.Fatalf("older published snapshot mutated: %+v", olderPublished)
	}
	if got.Other["other"].Name != "unrelated" {
		t.Fatal("unrelated collection changed")
	}
}
func TestMutateEntityCreateDeleteNoOpAndFallback(t *testing.T) {
	ctx := context.Background()
	for _, fallback := range []bool{false, true} {
		t.Run(fmt.Sprint(fallback), func(t *testing.T) {
			concrete := newEntityTestStore("")
			var store statestore.Store[entityTestDoc] = concrete
			if fallback {
				store = &entityFallbackStore{delegate: concrete}
			}
			added, err := updateEntityTestItem(ctx, store, "new", func(current *entityTestItem) (*entityTestItem, error) {
				if current != nil {
					t.Fatal("unexpected existing key")
				}
				return &entityTestItem{Name: "added"}, nil
			})
			if err != nil || added == nil || added.Name != "added" {
				t.Fatalf("create=%+v %v", added, err)
			}
			unchanged, err := updateEntityTestItem(ctx, store, "new", func(current *entityTestItem) (*entityTestItem, error) { return current, nil })
			if err != nil || unchanged.Name != "added" {
				t.Fatalf("no-op=%+v %v", unchanged, err)
			}
			deleted, err := updateEntityTestItem(ctx, store, "new", func(*entityTestItem) (*entityTestItem, error) { return nil, nil })
			if err != nil || deleted != nil {
				t.Fatalf("delete=%+v %v", deleted, err)
			}
			if _, ok := store.Get().Items["new"]; ok {
				t.Fatal("deleted key survived")
			}
			missing, err := updateEntityTestItem(ctx, store, "new", func(current *entityTestItem) (*entityTestItem, error) {
				if current != nil {
					t.Fatal("key resurrected")
				}
				return nil, nil
			})
			if err != nil || missing != nil {
				t.Fatalf("missing delete=%+v %v", missing, err)
			}
		})
	}
}

// A named field deliberately hides the optional Store entity method.
type entityFallbackStore struct{ delegate *Store[entityTestDoc] }

func (s *entityFallbackStore) Load(ctx context.Context) (entityTestDoc, error) {
	return s.delegate.Load(ctx)
}
func (s *entityFallbackStore) Get() entityTestDoc { return s.delegate.Get() }
func (s *entityFallbackStore) Loaded() bool       { return s.delegate.Loaded() }
func (s *entityFallbackStore) Mutate(ctx context.Context, fn func(*entityTestDoc) error) (entityTestDoc, error) {
	return s.delegate.Mutate(ctx, fn)
}

func TestMutateEntityFailuresPreserveJSONAndDoNotResurrect(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.json")
	store := newEntityTestStore(path)
	_, err := updateEntityTestItem(ctx, store, "existing", func(item *entityTestItem) (*entityTestItem, error) { item.Count = 1; return item, nil })
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("reject candidate")
	if _, err := updateEntityTestItem(ctx, store, "existing", func(item *entityTestItem) (*entityTestItem, error) {
		item.Nested["key"][0] = "bad"
		return item, sentinel
	}); !errors.Is(err, sentinel) {
		t.Fatalf("callback=%v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	if _, err := updateEntityTestItem(canceled, store, "existing", func(item *entityTestItem) (*entityTestItem, error) { item.Count = 99; cancel(); return item, nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled=%v", err)
	}
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("block"), 0600); err != nil {
		t.Fatal(err)
	}
	store.backend.(*fileDocumentBackend[entityTestDoc]).path = filepath.Join(blocker, "state.json")
	if _, err := updateEntityTestItem(ctx, store, "existing", func(item *entityTestItem) (*entityTestItem, error) {
		item.Count = 99
		item.Nested["key"][0] = "bad"
		return item, nil
	}); err == nil {
		t.Fatal("expected write failure")
	}
	store.backend.(*fileDocumentBackend[entityTestDoc]).path = path
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("failed mutation changed durable JSON")
	}
	if got := store.Get().Items["existing"]; got.Count != 1 || got.Nested["key"][0] != "original" {
		t.Fatalf("failed mutation changed cache: %+v", got)
	}
	if _, err := updateEntityTestItem(ctx, store, "later", func(*entityTestItem) (*entityTestItem, error) { return &entityTestItem{Name: "later"}, nil }); err != nil {
		t.Fatal(err)
	}
	recovered := newEntityTestStore(path)
	reloaded, err := recovered.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Items["existing"].Count != 1 || reloaded.Items["existing"].Nested["key"][0] != "original" {
		t.Fatalf("failure resurrected: %+v", reloaded)
	}
}
func TestMutateEntityConcurrentNestedReadsAndUnrelatedWriters(t *testing.T) {
	ctx := context.Background()
	store := newEntityTestStore("")
	if err := statestore.EnsureLoaded(ctx, store); err != nil {
		t.Fatal(err)
	}
	store.mu.RLock()
	older := store.value
	store.mu.RUnlock()
	var workers sync.WaitGroup
	for worker := 0; worker < 4; worker++ {
		id := fmt.Sprint(worker)
		workers.Add(1)
		go func() {
			defer workers.Done()
			for n := 0; n < 30; n++ {
				if _, err := updateEntityTestItem(ctx, store, id, func(item *entityTestItem) (*entityTestItem, error) {
					if item == nil {
						item = &entityTestItem{Name: id, Nested: map[string][]string{"key": {"value"}}}
					}
					item.Count++
					item.Nested["key"][0] = fmt.Sprint(item.Count)
					return item, nil
				}); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	workers.Add(1)
	go func() {
		defer workers.Done()
		for n := 0; n < 100; n++ {
			if _, err := statestore.ReadProjection(ctx, store, func(doc entityTestDoc) map[string]entityTestItem { return doc.Items }); err != nil {
				t.Error(err)
			}
			if _, err := deepClone(older); err != nil {
				t.Error(err)
			}
		}
	}()
	workers.Add(1)
	go func() {
		defer workers.Done()
		for n := 0; n < 10; n++ {
			if _, err := store.Mutate(ctx, func(doc *entityTestDoc) error {
				item := doc.Other["other"]
				item.Count++
				doc.Other["other"] = item
				return nil
			}); err != nil {
				t.Error(err)
			}
		}
	}()
	workers.Wait()
	got := store.Get()
	for id := 0; id < 4; id++ {
		if got.Items[fmt.Sprint(id)].Count != 30 {
			t.Fatalf("lost update: %+v", got)
		}
	}
	if got.Other["other"].Count != 10 || older.Items["existing"].Nested["key"][0] != "original" {
		t.Fatalf("unrelated/snapshot update lost: %+v", got)
	}
}
func TestBulkMutationRetainedCallbackCannotChangeLiveState(t *testing.T) {
	store := newEntityTestStore("")
	ctx := context.Background()
	if err := statestore.EnsureLoaded(ctx, store); err != nil {
		t.Fatal(err)
	}
	var retained *entityTestDoc
	returned, err := store.Mutate(ctx, func(doc *entityTestDoc) error {
		retained = doc
		item := doc.Items["existing"]
		item.Name = "committed"
		doc.Items["existing"] = item
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	retained.Items["existing"].Nested["key"][0] = "callback changed"
	returned.Items["existing"] = entityTestItem{Name: "result changed"}
	if got := store.Get().Items["existing"]; got.Name != "committed" || got.Nested["key"][0] != "original" {
		t.Fatalf("bulk alias escaped: %+v", got)
	}
	failed, err := store.Mutate(ctx, func(doc *entityTestDoc) error {
		doc.Items["existing"].Nested["key"][0] = "failed"
		return errors.New("reject")
	})
	if err == nil || failed.Items != nil {
		t.Fatalf("error leaked document: %+v %v", failed, err)
	}
}

func TestMutateEntityRejectsUnsupportedCandidateBeforePersistence(t *testing.T) {
	type document struct {
		Items map[string]uncloneableDoc `json:"items"`
	}
	path := filepath.Join(t.TempDir(), "entities.json")
	store := NewFile(path, func() document { return document{Items: map[string]uncloneableDoc{"one": {Version: 1}}} }, nil)
	ctx := context.Background()
	if _, err := statestore.MutateEntity(ctx, store, "Items", "one", func(item *uncloneableDoc) (*uncloneableDoc, error) { item.Version = 2; return item, nil }); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	result, err := statestore.MutateEntity(ctx, store, "Items", "one", func(item *uncloneableDoc) (*uncloneableDoc, error) {
		item.Version = 99
		item.Broken = make(chan string)
		return item, nil
	})
	if err == nil || result != nil {
		t.Fatalf("unsupported result=%+v %v", result, err)
	}
	if got := store.Get().Items["one"]; got.Version != 2 || got.Broken != nil {
		t.Fatalf("unsupported candidate published: %+v", got)
	}
	after, err := os.ReadFile(path)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("unsupported candidate changed durable JSON: %v", err)
	}
}

func TestMutateEntityCanceledBeforeEntryDoesNotLoadOrCallBack(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	store := newEntityTestStore("")
	called := false
	if _, err := updateEntityTestItem(ctx, store, "existing", func(item *entityTestItem) (*entityTestItem, error) { called = true; return item, nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation=%v", err)
	}
	if called || store.Loaded() {
		t.Fatalf("canceled request did work: called=%v loaded=%v", called, store.Loaded())
	}
}

func TestMutateEntityValidatesCollectionAndTypeBeforeCallback(t *testing.T) {
	store := newEntityTestStore("")
	ctx := context.Background()
	called := false
	for _, collection := range []string{"Missing", "Version"} {
		if _, err := statestore.MutateEntity(ctx, store, collection, "key", func(item *entityTestItem) (*entityTestItem, error) { called = true; return item, nil }); err == nil {
			t.Fatalf("accepted invalid collection %q", collection)
		}
	}
	if _, err := statestore.MutateEntity(ctx, store, "Items", "key", func(item *string) (*string, error) { called = true; return item, nil }); err == nil {
		t.Fatal("accepted mismatched entity type")
	}
	if called {
		t.Fatal("invalid adapter invoked mutation callback")
	}
}
