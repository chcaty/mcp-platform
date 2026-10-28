package work

import (
	"context"
	"reflect"
	"testing"

	docstore "github.com/mcp-platform/manager/internal/storage/document"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

type workItem struct{ Phase, Created string }
type workDocument struct {
	Jobs  map[string]workItem
	Other map[string]workItem
}

func testPendingStore() *docstore.Store[workDocument] {
	return docstore.NewFile("", func() workDocument {
		return workDocument{Jobs: map[string]workItem{"later": {"queued", "2"}, "earlier": {"queued", "1"}, "done": {"done", "0"}}, Other: map[string]workItem{}}
	}, nil)
}

func trackTestWork(store statestore.Store[workDocument]) *Pending {
	return Track(store, "Jobs", func(d workDocument) map[string]workItem { return d.Jobs }, func(item workItem) (string, bool) { return item.Created, item.Phase == "queued" })
}

func TestPendingTracksCommittedMembershipAndOrder(t *testing.T) {
	ctx := context.Background()
	store := testPendingStore()
	index := trackTestWork(store)
	defer index.Close()
	assertIDs := func(want []string) {
		t.Helper()
		ids, err := index.IDs(ctx)
		if err != nil || !reflect.DeepEqual(ids, want) {
			t.Fatalf("pending=%v %v; want %v", ids, err, want)
		}
	}
	assertIDs([]string{"earlier", "later"})
	select {
	case <-index.Changed():
		t.Fatal("reading pending jobs emitted a change")
	default:
	}
	_, err := statestore.MutateEntity(ctx, store, "Jobs", "earlier", func(item *workItem) (*workItem, error) { item.Phase = "done"; return item, nil })
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-index.Changed():
	default:
		t.Fatal("commit did not wake dispatch")
	}
	assertIDs([]string{"later"})
	if _, err := statestore.MutateEntity(ctx, store, "Other", "foreign", func(*workItem) (*workItem, error) { return &workItem{"queued", "0"}, nil }); err != nil {
		t.Fatal(err)
	}
	select {
	case <-index.Changed():
		t.Fatal("unrelated collection woke dispatch")
	default:
	}
	if _, err := store.Mutate(ctx, func(d *workDocument) error {
		delete(d.Jobs, "later")
		d.Jobs["b"] = workItem{"queued", "0"}
		d.Jobs["a"] = workItem{"queued", "0"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	assertIDs([]string{"a", "b"})
}

type unobservedStore struct {
	statestore.Store[workDocument]
}

func TestPendingFallbackReadsUnobservedStore(t *testing.T) {
	ctx := context.Background()
	store := unobservedStore{testPendingStore()}
	index := trackTestWork(store)
	defer index.Close()
	if _, err := index.IDs(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Mutate(ctx, func(d *workDocument) error { clear(d.Jobs); return nil }); err != nil {
		t.Fatal(err)
	}
	if ids, err := index.IDs(ctx); err != nil || len(ids) != 0 {
		t.Fatalf("fallback used a stale index: %v %v", ids, err)
	}
}
