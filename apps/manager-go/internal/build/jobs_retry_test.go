package build

import (
	"context"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestRetryPinsTheResolvedCommitAfterRestart(t *testing.T) {
	ctx := t.Context()
	store := newBuildStore(t)
	if _, err := store.Load(ctx); err != nil {
		t.Fatal(err)
	}
	commit := strings.Repeat("a", 40)
	if _, err := store.Mutate(ctx, func(d *Document) error {
		d.Jobs["interrupted"] = contracts.BuildJob{
			ID: "interrupted", RepoID: "repo", McpID: "svc",
			Commit: commit, Phase: contracts.BuildBuilding, PipIndexPreset: "official",
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	manager := New(Options{Store: store, LogDirectory: t.TempDir()})
	manager.PauseWork()
	t.Cleanup(manager.StopWork)
	if err := manager.PrepareRecovery(ctx); err != nil {
		t.Fatal(err)
	}
	job, err := manager.Retry(ctx, "interrupted")
	if err != nil || job == nil || job.Ref != commit || job.PipIndexPreset != "official" {
		t.Fatalf("retry lost the resolved commit or build options: job=%+v err=%v", job, err)
	}
}

func TestRetryStartsAFreshJob(t *testing.T) {
	ctx := context.Background()
	catalog := newFakeCatalog()
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{RepoID: "repo", ID: "mcp", Commit: "abc123", ImageRepository: "registry.example.test/mcp"}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{Spec: contracts.RepositorySpec{ID: "repo", URL: "https://example.test/repo.git", Ref: "main"}}
	store := newBuildStore(t)
	if _, err := store.Load(ctx); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if _, err := store.Mutate(ctx, func(document *Document) error {
		document.Jobs["failed"] = contracts.BuildJob{ID: "failed", RepoID: "repo", McpID: "mcp", Ref: "reviewed-commit", Phase: contracts.BuildFailed, CreatedAt: "2025-01-01T00:00:00.000Z"}
		document.Jobs["done"] = contracts.BuildJob{ID: "done", RepoID: "repo", McpID: "mcp", Phase: contracts.BuildDone, CreatedAt: "2025-01-01T00:00:00.000Z"}
		return nil
	}); err != nil {
		t.Fatalf("Mutate() error = %v", err)
	}
	manager := New(Options{Store: store, Catalog: catalog, LogDirectory: t.TempDir(), Executor: &fakeExecutor{}})
	// Retry starts a background build. Drain it before TempDir cleanup, even
	// when an assertion fails, so log/state writes cannot race directory removal.
	t.Cleanup(func() {
		waitForBuildCondition(t, "retry worker to exit", manager.queue.Idle)
	})

	retried, err := manager.Retry(ctx, "failed")
	if err != nil {
		t.Fatalf("Retry() error = %v", err)
	}
	if retried == nil || retried.ID == "failed" || retried.Phase != contracts.BuildQueued {
		t.Fatalf("Retry() = %+v, want a fresh queued job", retried)
	}
	if retried.RepoID != "repo" || retried.McpID != "mcp" || retried.Ref != "reviewed-commit" {
		t.Fatalf("Retry() did not copy the target: %+v", retried)
	}

	notRetryable, err := manager.Retry(ctx, "done")
	if err != nil {
		t.Fatalf("Retry() error = %v", err)
	}
	if notRetryable != nil {
		t.Fatalf("Retry() on a done job = %+v, want nil", notRetryable)
	}
	unknown, err := manager.Retry(ctx, "nope")
	if err != nil {
		t.Fatalf("Retry() error = %v", err)
	}
	if unknown != nil {
		t.Fatalf("Retry() on an unknown job = %+v, want nil", unknown)
	}
	waitForBuildCondition(t, "retried job to finish", func() bool {
		current, err := manager.Job(ctx, retried.ID)
		return err == nil && current != nil && current.Phase == contracts.BuildDone
	})
}
