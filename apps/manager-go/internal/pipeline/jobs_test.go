package pipeline

import (
	"context"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestPipelineListReturnsNewestFirst(t *testing.T) {
	ctx := context.Background()
	store := newPipelineTestStore(t)
	if _, err := store.Load(ctx); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if _, err := store.Mutate(ctx, func(document *Document) error {
		document.Pipelines["older"] = Record{Pipeline: contracts.Pipeline{ID: "older", Phase: contracts.PipelineDone, CreatedAt: "2025-01-01T00:00:00.000Z"}}
		document.Pipelines["newer"] = Record{Pipeline: contracts.Pipeline{ID: "newer", Phase: contracts.PipelineDone, CreatedAt: "2025-02-01T00:00:00.000Z"}}
		return nil
	}); err != nil {
		t.Fatalf("Mutate() error = %v", err)
	}
	manager := New(Options{Store: store})
	pipelines, err := manager.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(pipelines) != 2 || pipelines[0].ID != "newer" || pipelines[1].ID != "older" {
		t.Fatalf("List() = %+v, want newer first", pipelines)
	}
	if _, err := manager.Get(ctx, "missing"); err != nil {
		t.Fatalf("Get() on a missing pipeline error = %v", err)
	}
	missing, err := manager.Get(ctx, "missing")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if missing != nil {
		t.Fatalf("Get() on a missing pipeline = %+v, want nil", missing)
	}
}
