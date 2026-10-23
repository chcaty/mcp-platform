package build

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

func TestPrepareRecovery(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "builds.json")
	document := CreateDefaultBuilds()
	document.Jobs["building"] = contracts.BuildJob{ID: "building", RepoID: "repo", McpID: "mcp", Phase: contracts.BuildBuilding, CreatedAt: "2025-01-01T00:00:00.000Z", StartedAt: "2025-01-01T00:00:01.000Z"}
	document.Jobs["done"] = contracts.BuildJob{ID: "done", RepoID: "repo", McpID: "mcp", Phase: contracts.BuildDone, CreatedAt: "2025-01-01T00:00:00.000Z", FinishedAt: "2025-01-01T00:00:02.000Z"}
	document.Jobs["queued"] = contracts.BuildJob{ID: "queued", RepoID: "repo", McpID: "mcp", Phase: contracts.BuildQueued, CreatedAt: "2025-01-01T00:00:00.000Z"}
	data, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal document: %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write document: %v", err)
	}

	catalog := newFakeCatalog()
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{RepoID: "repo", ID: "mcp", Commit: "abc123", ImageRepository: "registry.example.test/mcp"}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{Spec: contracts.RepositorySpec{ID: "repo", URL: "https://example.test/repo.git", Ref: "main"}}
	manager := NewManager(ManagerOptions{
		Store:        database.NewFileDocStore(path, CreateDefaultBuilds, NormalizeBuildsDocument),
		Catalog:      catalog,
		LogDirectory: filepath.Join(t.TempDir(), "logs"),
		Executor:     &fakeExecutor{},
	})

	if err := manager.PrepareRecovery(ctx); err != nil {
		t.Fatalf("PrepareRecovery() error = %v", err)
	}

	interrupted, err := manager.Job(ctx, "building")
	if err != nil {
		t.Fatalf("Job() error = %v", err)
	}
	if interrupted.Phase != contracts.BuildFailed {
		t.Fatalf("interrupted phase = %q, want failed", interrupted.Phase)
	}
	if interrupted.Error != BuildInterruptedMessage {
		t.Fatalf("interrupted error = %q, want the interrupted message", interrupted.Error)
	}
	if interrupted.FinishedAt == "" {
		t.Fatal("interrupted job has no finishedAt")
	}
	logLines, err := manager.ReadLog(ctx, "building", 50)
	if err != nil {
		t.Fatalf("ReadLog() error = %v", err)
	}
	if !strings.Contains(strings.Join(logLines, "\n"), BuildInterruptedMessage) {
		t.Fatalf("interrupted job log does not record the message: %v", logLines)
	}

	untouched, err := manager.Job(ctx, "done")
	if err != nil {
		t.Fatalf("Job() error = %v", err)
	}
	if untouched.Phase != contracts.BuildDone || untouched.Error != "" || untouched.FinishedAt != "2025-01-01T00:00:02.000Z" {
		t.Fatalf("terminal job was modified: %+v", untouched)
	}

	waitForBuildCondition(t, "re-queued job to finish", func() bool {
		current, err := manager.Job(ctx, "queued")
		return err == nil && current != nil && current.Phase == contracts.BuildDone
	})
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
	if _, err := store.Mutate(ctx, func(document *BuildsDocument) error {
		document.Jobs["failed"] = contracts.BuildJob{ID: "failed", RepoID: "repo", McpID: "mcp", Ref: "reviewed-commit", Phase: contracts.BuildFailed, CreatedAt: "2025-01-01T00:00:00.000Z"}
		document.Jobs["done"] = contracts.BuildJob{ID: "done", RepoID: "repo", McpID: "mcp", Phase: contracts.BuildDone, CreatedAt: "2025-01-01T00:00:00.000Z"}
		return nil
	}); err != nil {
		t.Fatalf("Mutate() error = %v", err)
	}
	manager := NewManager(ManagerOptions{Store: store, Catalog: catalog, LogDirectory: t.TempDir(), Executor: &fakeExecutor{}})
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
