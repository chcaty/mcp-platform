package build

import (
	"context"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestNewManagerDefaults(t *testing.T) {
	t.Setenv("IMAGE_BUILDER", "")
	t.Setenv("MCP_BUILD_PUSH_RETRIES", "")
	t.Setenv("MCP_BUILD_PUSH_RETRY_DELAY_MS", "")
	manager := NewManager(ManagerOptions{})
	if manager.BuilderName() != "mcp-builder" {
		t.Fatalf("BuilderName() = %q, want mcp-builder", manager.BuilderName())
	}
	if manager.queue.Concurrency() != 1 {
		t.Fatalf("concurrency = %d, want 1", manager.queue.Concurrency())
	}
	if manager.pushRetries != 2 {
		t.Fatalf("pushRetries = %d, want 2", manager.pushRetries)
	}
	if manager.pushRetryDelayMs != 3000 {
		t.Fatalf("pushRetryDelayMs = %d, want 3000", manager.pushRetryDelayMs)
	}

	t.Setenv("IMAGE_BUILDER", "custom-builder")
	t.Setenv("MCP_BUILD_PUSH_RETRIES", "5")
	t.Setenv("MCP_BUILD_PUSH_RETRY_DELAY_MS", "25")
	fromEnv := NewManager(ManagerOptions{})
	if fromEnv.BuilderName() != "custom-builder" || fromEnv.pushRetries != 5 || fromEnv.pushRetryDelayMs != 25 {
		t.Fatalf("environment defaults not applied: builder=%q retries=%d delay=%d",
			fromEnv.BuilderName(), fromEnv.pushRetries, fromEnv.pushRetryDelayMs)
	}

	explicit := NewManager(ManagerOptions{Builder: "explicit", Concurrency: 3, PushRetries: 1, PushRetryDelayMs: 10})
	if explicit.BuilderName() != "explicit" || explicit.queue.Concurrency() != 3 || explicit.pushRetries != 1 || explicit.pushRetryDelayMs != 10 {
		t.Fatalf("explicit options not applied: builder=%q concurrency=%d retries=%d delay=%d",
			explicit.BuilderName(), explicit.queue.Concurrency(), explicit.pushRetries, explicit.pushRetryDelayMs)
	}
}

func TestStatusReportsBuilderAndMissingExecutor(t *testing.T) {
	ctx := context.Background()
	manager := NewManager(ManagerOptions{Executor: &fakeExecutor{}})
	status, err := manager.Status(ctx)
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if status.Status != BuildkitOK || status.Builder != "mcp-builder" {
		t.Fatalf("Status() = %+v, want an ok mcp-builder", status)
	}
	if status.Detail == "" {
		t.Fatal("Status() must report the builder detail line")
	}

	if _, err := NewManager(ManagerOptions{}).Status(ctx); err == nil {
		t.Fatal("Status() without an executor should fail")
	}
}

func TestListReturnsNewestFirst(t *testing.T) {
	ctx := context.Background()
	store := newBuildStore(t)
	if _, err := store.Load(ctx); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if _, err := store.Mutate(ctx, func(document *BuildsDocument) error {
		document.Jobs["older"] = contracts.BuildJob{ID: "older", Phase: contracts.BuildDone, CreatedAt: "2025-01-01T00:00:00.000Z"}
		document.Jobs["newer"] = contracts.BuildJob{ID: "newer", Phase: contracts.BuildDone, CreatedAt: "2025-02-01T00:00:00.000Z"}
		return nil
	}); err != nil {
		t.Fatalf("Mutate() error = %v", err)
	}
	manager := NewManager(ManagerOptions{Store: store, Catalog: newFakeCatalog(), LogDirectory: t.TempDir()})
	jobs, err := manager.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(jobs) != 2 || jobs[0].ID != "newer" || jobs[1].ID != "older" {
		t.Fatalf("List() = %+v, want newer first", jobs)
	}
}

func TestNormalizeBuildsDocument(t *testing.T) {
	normalized := NormalizeBuildsDocument(BuildsDocument{})
	if normalized.Version != 1 {
		t.Fatalf("version = %d, want 1", normalized.Version)
	}
	if normalized.Jobs == nil {
		t.Fatal("jobs map is nil, want an empty map")
	}
	normalized = NormalizeBuildsDocument(BuildsDocument{Version: 7, Jobs: map[string]contracts.BuildJob{"a": {ID: "a"}}})
	if normalized.Version != 1 || len(normalized.Jobs) != 1 {
		t.Fatalf("normalized = %+v, want version 1 with the existing jobs", normalized)
	}
}

// TestBuildSyncsTheRepositoryBeforeResolving pins the missing sync: the job log
// said "syncing repository" while the entry was read from the last scan, so a
// build could compile a stale commit — or fail with "MCP not found" for a
// repository that had simply never been cloned.
