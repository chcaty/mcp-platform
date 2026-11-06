package build

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestBuildRejectsStaleCatalogAfterSyncFailure(t *testing.T) {
	ctx := context.Background()
	catalog := newFakeCatalog()
	catalog.syncErr = errors.New("Git is offline")
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{RepoID: "repo", ID: "mcp", Commit: "old-commit", ImageRepository: "registry.test/mcp"}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{
		Spec:     contracts.RepositorySpec{ID: "repo", Ref: "main"},
		Checkout: &contracts.RepositoryCheckout{Commit: "old-commit", Error: "Git is offline"},
	}
	executor := &fakeExecutor{}
	manager := New(Options{Store: newBuildStore(t), Catalog: catalog, Executor: executor, LogDirectory: t.TempDir()})
	job, err := manager.Trigger(ctx, "repo", "mcp", "")
	if err != nil {
		t.Fatal(err)
	}
	waitForBuildCondition(t, "stale build rejection", func() bool {
		current, err := manager.Job(ctx, job.ID)
		return err == nil && current != nil && current.Phase == contracts.BuildFailed
	})
	if len(executor.inputs()) != 0 {
		t.Fatal("build used stale catalog after a failed refresh")
	}
}

func TestBuildRejectsDifferentCommitBeforeCallingExecutor(t *testing.T) {
	ctx := context.Background()
	catalog := newFakeCatalog()
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{RepoID: "repo", ID: "mcp", Commit: strings.Repeat("b", 40)}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{Spec: contracts.RepositorySpec{ID: "repo"}}
	executor := &fakeExecutor{}
	manager := New(Options{
		Store:        newBuildStore(t),
		Catalog:      catalog,
		LogDirectory: t.TempDir(),
		Executor:     executor,
	})
	job, err := manager.Trigger(ctx, "repo", "mcp", strings.Repeat("a", 40))
	if err != nil {
		t.Fatalf("Trigger() error = %v", err)
	}
	waitForBuildCondition(t, "job to finish", func() bool {
		current, err := manager.Job(ctx, job.ID)
		return err == nil && current != nil && current.Phase == contracts.BuildFailed
	})
	if len(executor.inputs()) != 0 {
		t.Fatal("build ran with a commit different from the requested SHA")
	}
}

func TestBuildSyncsTheRepositoryBeforeResolving(t *testing.T) {
	ctx := context.Background()
	catalog := newFakeCatalog()
	catalog.entries["repo/weather"] = &contracts.CatalogMcp{
		RepoID: "repo", ID: "weather", ImageRepository: "registry.local/weather", Commit: "abc123",
	}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{
		Spec: contracts.RepositorySpec{ID: "repo", URL: "https://git.local/repo.git"},
	}
	digest := "sha512:" + strings.Repeat("a", 128)
	manager := New(Options{
		Store:        newBuildStore(t),
		Catalog:      catalog,
		LogDirectory: filepath.Join(t.TempDir(), "build-logs"),
		Executor:     &fakeExecutor{result: ExecutionResult{Digest: digest}},
	})

	job, err := manager.Trigger(ctx, "repo", "weather", "")
	if err != nil {
		t.Fatalf("Trigger: %v", err)
	}
	waitForBuildCondition(t, "the build to finish", func() bool {
		current, err := manager.Job(ctx, job.ID)
		return err == nil && current != nil && current.Phase == contracts.BuildDone && current.Digest == digest
	})

	if len(catalog.synced) != 1 || catalog.synced[0] != "repo" {
		t.Fatalf("synced = %v, want the built repository", catalog.synced)
	}
}
