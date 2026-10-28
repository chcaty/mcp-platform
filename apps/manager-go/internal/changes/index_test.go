package changes

import (
	"context"
	"sync"
	"testing"
	"time"

	docstore "github.com/mcp-platform/manager/internal/storage/document"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

type record struct{ Repo, MCP, Value string }
type document struct{ Records map[string]record }

func tracked(t *testing.T) (*docstore.Store[document], *Index) {
	t.Helper()
	store := docstore.NewFile("", func() document { return document{Records: map[string]record{}} }, nil)
	index := Track(store, "Records", func(d document) map[string]record { return d.Records }, func(_ string, r record) Scope { return Scope{r.Repo, r.MCP} })
	if _, err := store.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	return store, index
}

func put(t *testing.T, store statestore.Store[document], id string, value *record) {
	t.Helper()
	if _, err := statestore.MutateEntity(context.Background(), store, "Records", id, func(*record) (*record, error) { return value, nil }); err != nil {
		t.Fatal(err)
	}
}

func TestScopedRevisionsDoNotExposeOtherServices(t *testing.T) {
	store, index := tracked(t)
	allow := func(id string) bool { return id == "allowed" }
	first := index.Watch("repo", allow)
	global := index.WatchAll()
	if !first.Available {
		t.Fatal("observable store reported unavailable")
	}
	put(t, store, "foreign-repo", &record{Repo: "other", MCP: "allowed"})
	select {
	case <-global.Changed:
	default:
		t.Fatal("collection reader missed a repository change")
	}
	select {
	case <-first.Changed:
		t.Fatal("foreign repository woke reader")
	default:
	}
	put(t, store, "foreign-mcp", &record{Repo: "repo", MCP: "denied"})
	if next := index.Watch("repo", allow); next.Value != first.Value {
		t.Fatal("foreign MCP changed visible version")
	}
	put(t, store, "one", &record{Repo: "repo", MCP: "allowed", Value: "first"})
	next := index.Watch("repo", allow)
	if next.Value == first.Value {
		t.Fatal("authorized update did not change version")
	}
	put(t, store, "one", &record{Repo: "repo", MCP: "allowed", Value: "first"})
	select {
	case <-next.Changed:
		t.Fatal("no-op emitted a notification")
	default:
	}
	put(t, store, "one", &record{Repo: "new-repo", MCP: "other"})
	if index.Watch("repo", allow).Value == next.Value {
		t.Fatal("old scope did not observe record moving away")
	}
	newScope := index.Watch("new-repo", nil)
	put(t, store, "one", nil)
	if index.Watch("new-repo", nil).Value == newScope.Value {
		t.Fatal("deletion was not observed")
	}
}

func TestUnsupportedStoresKeepPollingAvailable(t *testing.T) {
	store, _ := tracked(t)
	wrapped := struct{ statestore.Store[document] }{store}
	index := Track(wrapped, "Records", func(d document) map[string]record { return d.Records }, func(_ string, r record) Scope { return Scope{r.Repo, r.MCP} })
	if index.Watch("repo", nil).Available || index.WatchAll().Available {
		t.Fatal("unsupported store advertised reliable notifications")
	}
}

func TestBulkWritesAndSubscriptionRace(t *testing.T) {
	store, index := tracked(t)
	for i := 0; i < 50; i++ {
		before := index.Watch("repo", nil)
		done := make(chan error, 1)
		go func() {
			_, err := store.Mutate(context.Background(), func(d *document) error {
				r := d.Records["one"]
				r.Repo, r.MCP = "repo", "mcp"
				r.Value += "x"
				d.Records["one"] = r
				return nil
			})
			done <- err
		}()
		select {
		case <-before.Changed:
		case <-time.After(2 * time.Second):
			t.Fatal("lost a commit between snapshot and wait")
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if index.Watch("repo", nil).Value == before.Value {
			t.Fatal("bulk change was not versioned")
		}
	}
}

func TestConcurrentWritersAndReaders(t *testing.T) {
	store, index := tracked(t)
	var group sync.WaitGroup
	for i := 0; i < 4; i++ {
		group.Go(func() {
			for n := 0; n < 30; n++ {
				_, err := statestore.MutateEntity(context.Background(), store, "Records", "one", func(previous *record) (*record, error) {
					if previous == nil {
						previous = &record{Repo: "repo", MCP: "mcp"}
					}
					previous.Value += "x"
					return previous, nil
				})
				if err != nil {
					t.Error(err)
					return
				}
				index.Watch("repo", nil)
			}
		})
	}
	group.Wait()
	if got := len(store.Get().Records["one"].Value); got != 120 {
		t.Fatalf("lost writes: %d", got)
	}
}
