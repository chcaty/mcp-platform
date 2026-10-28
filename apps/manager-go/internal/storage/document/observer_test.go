package document

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

func TestObserveChangesFollowsCommittedMutations(t *testing.T) {
	ctx := context.Background()
	store := NewFile("", newTestDoc, nil)
	var events []statestore.Change[testDoc]
	unsubscribe, ok := statestore.ObserveChanges[testDoc](store, func(change statestore.Change[testDoc]) { events = append(events, change) })
	if !ok {
		t.Fatal("file store is not observable")
	}
	if _, err := store.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatal("load is not a mutation")
	}
	set := func(name string) error {
		_, err := statestore.MutateEntity(ctx, store, "Items", "one", func(*testItem) (*testItem, error) { return &testItem{Name: name}, nil })
		return err
	}
	if err := set("first"); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Collection != "Items" || events[0].ID != "one" || events[0].After.Items["one"].Name != "first" {
		t.Fatalf("%+v", events)
	}
	if err := set("first"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Mutate(ctx, func(*testDoc) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatal("no-op mutations emitted changes")
	}
	if _, err := store.Mutate(ctx, func(document *testDoc) error {
		document.Items["one"] = testItem{Name: "discarded"}
		return errors.New("abort")
	}); err == nil {
		t.Fatal("expected callback failure")
	}
	if len(events) != 1 {
		t.Fatal("failed mutation emitted a change")
	}
	if _, err := store.Mutate(ctx, func(document *testDoc) error { delete(document.Items, "one"); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[1].Before.Items["one"].Name != "first" || len(events[1].After.Items) != 0 {
		t.Fatalf("%+v", events)
	}
	unsubscribe()
	unsubscribe()
	if err := set("unobserved"); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatal("listener was not removed")
	}
}

func TestObserveChangesDoesNotPublishPersistenceFailure(t *testing.T) {
	// A failed backend write must never publish state or a change notification.
	store := NewFile(filepath.Join(t.TempDir(), "parent", "state.json"), newTestDoc, nil)
	ctx := context.Background()
	if _, err := store.Load(ctx); err != nil {
		t.Fatal(err)
	}
	failed := &failingDocumentBackend[testDoc]{documentBackend: store.backend}
	store.backend = failed
	changes := 0
	statestore.ObserveChanges[testDoc](store, func(statestore.Change[testDoc]) { changes++ })
	_, err := statestore.MutateEntity(ctx, store, "Items", "one", func(*testItem) (*testItem, error) { return &testItem{Name: "failed"}, nil })
	if err == nil || changes != 0 || len(store.Get().Items) != 0 {
		t.Fatalf("err=%v changes=%d", err, changes)
	}
	_, err = store.Mutate(ctx, func(d *testDoc) error { d.Items["two"] = testItem{Name: "failed"}; return nil })
	if err == nil || changes != 0 || len(store.Get().Items) != 0 {
		t.Fatalf("bulk err=%v changes=%d", err, changes)
	}
}

type failingDocumentBackend[T any] struct{ documentBackend[T] }

func (s *failingDocumentBackend[T]) persist(context.Context, T, T) error {
	return errors.New("persistence failed")
}

func (s *failingDocumentBackend[T]) persistEntity(context.Context, T, string, string, statestore.EntityChange) error {
	return errors.New("persistence failed")
}
