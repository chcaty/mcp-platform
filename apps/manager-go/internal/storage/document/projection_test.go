package document

import (
	"context"
	"errors"
	"sync"
	"testing"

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
