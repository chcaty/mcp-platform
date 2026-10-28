package document

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

type projectionDocument struct{ Items map[string][]string }

func TestReadProjectionCopiesSelectedValues(t *testing.T) {
	store := NewFile("", func() projectionDocument {
		return projectionDocument{Items: map[string][]string{"one": {"original"}, "two": {"other"}}}
	}, nil)
	selected, err := statestore.ReadProjection(context.Background(), store, func(doc projectionDocument) []string { return doc.Items["one"] })
	if err != nil {
		t.Fatal(err)
	}
	selected[0] = "modified"
	if got := store.Get().Items["one"][0]; got != "original" {
		t.Fatalf("result aliased live state: %q", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := statestore.ReadProjection(ctx, store, func(doc projectionDocument) int { return len(doc.Items) }); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel=%v", err)
	}
}

func TestReadProjectionDoesNotDelayPublishingAndKeepsItsSnapshot(t *testing.T) {
	for _, entity := range []bool{false, true} {
		t.Run(map[bool]string{false: "document mutation", true: "entity mutation"}[entity], func(t *testing.T) {
			store := newEntityTestStore("")
			if err := statestore.EnsureLoaded(t.Context(), store); err != nil {
				t.Fatal(err)
			}
			entered, release := make(chan struct{}), make(chan struct{})
			var releaseOnce sync.Once
			t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
			type projected struct {
				Name   string
				Nested string
			}
			type result struct {
				value projected
				err   error
			}
			readDone := make(chan result, 1)
			go func() {
				value, err := statestore.ReadProjection(t.Context(), store, func(doc entityTestDoc) projected {
					close(entered)
					<-release
					return projected{Name: doc.Items["existing"].Name, Nested: doc.Items["existing"].Nested["key"][0]}
				})
				readDone <- result{value, err}
			}()
			<-entered
			writeDone := make(chan error, 1)
			go func() {
				var err error
				if entity {
					_, err = updateEntityTestItem(t.Context(), store, "existing", func(item *entityTestItem) (*entityTestItem, error) {
						item.Name = "next"
						item.Nested["key"][0] = "next"
						return item, nil
					})
				} else {
					_, err = store.Mutate(t.Context(), func(doc *entityTestDoc) error {
						item := doc.Items["existing"]
						item.Name = "next"
						item.Nested["key"][0] = "next"
						doc.Items["existing"] = item
						return nil
					})
				}
				writeDone <- err
			}()
			select {
			case err := <-writeDone:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				releaseOnce.Do(func() { close(release) })
				<-writeDone
				t.Fatal("history projection blocked publication of a newer document")
			}
			if got := store.Get().Items["existing"].Name; got != "next" {
				t.Fatalf("current document=%s", got)
			}
			releaseOnce.Do(func() { close(release) })
			previous := <-readDone
			if previous.err != nil || previous.value.Name != "original" || previous.value.Nested != "original" {
				t.Fatalf("projection did not keep its older immutable snapshot: %+v", previous)
			}
		})
	}
}
func TestReadProjectionConcurrentMutation(t *testing.T) {
	store := NewFile("", func() projectionDocument { return projectionDocument{Items: map[string][]string{"one": {"original"}}} }, nil)
	ctx := context.Background()
	if _, err := store.Load(ctx); err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		for i := 0; i < 100; i++ {
			if _, err := store.Mutate(ctx, func(doc *projectionDocument) error { doc.Items["one"] = []string{"next"}; return nil }); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	go func() {
		defer workers.Done()
		for i := 0; i < 100; i++ {
			if _, err := statestore.ReadProjection(ctx, store, func(doc projectionDocument) []string { return doc.Items["one"] }); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	workers.Wait()
}
