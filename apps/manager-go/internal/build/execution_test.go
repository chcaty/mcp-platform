package build

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestBuildRejectsStaleCatalogAfterSyncFailure(t *testing.T) {
	ctx := context.Background()
	catalog := newFakeCatalog()
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{RepoID: "repo", ID: "mcp", Commit: "old-commit", ImageRepository: "registry.test/mcp"}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{
		Spec:     contracts.RepositorySpec{ID: "repo", Ref: "main"},
		Checkout: &contracts.RepositoryCheckout{Commit: "old-commit", Error: "Git is offline"},
	}
	executor := &fakeExecutor{}
	manager := NewManager(ManagerOptions{Store: newBuildStore(t), Catalog: catalog, Executor: executor, LogDirectory: t.TempDir()})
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

func TestSshKeyRepositoryDoesNotForwardStoredSecretRef(t *testing.T) {
	ctx := context.Background()
	catalog := newFakeCatalog()
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{RepoID: "repo", ID: "mcp", Commit: "abc123", ImageRepository: "registry.example.test/mcp"}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{Spec: contracts.RepositorySpec{
		ID:        "repo",
		URL:       "git@example.test:repo.git",
		Auth:      contracts.RepositoryAuthSSHKey,
		SecretRef: "env:SHOULD_NOT_BE_FORWARDED",
	}}
	executor := &fakeExecutor{}
	manager := NewManager(ManagerOptions{
		Store:        newBuildStore(t),
		Catalog:      catalog,
		LogDirectory: t.TempDir(),
		Executor:     executor,
	})
	job, err := manager.Trigger(ctx, "repo", "mcp", "main")
	if err != nil {
		t.Fatalf("Trigger() error = %v", err)
	}
	waitForBuildCondition(t, "job to finish", func() bool {
		current, err := manager.Job(ctx, job.ID)
		return err == nil && current != nil && current.Phase == contracts.BuildDone
	})
	inputs := executor.inputs()
	if len(inputs) != 1 {
		t.Fatalf("executor received %d builds, want 1", len(inputs))
	}
	if inputs[0].Authentication != string(contracts.RepositoryAuthSSHKey) {
		t.Fatalf("authentication = %q, want ssh-key", inputs[0].Authentication)
	}
	if inputs[0].SecretRef != "" {
		t.Fatalf("ssh-key repository forwarded its stored secretRef %q", inputs[0].SecretRef)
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
	manager := NewManager(ManagerOptions{
		Store:        newBuildStore(t),
		Catalog:      catalog,
		LogDirectory: filepath.Join(t.TempDir(), "build-logs"),
		Executor:     &fakeExecutor{result: ExecutionResult{Digest: "sha256:" + strings.Repeat("a", 64)}},
	})

	job, err := manager.Trigger(ctx, "repo", "weather", "")
	if err != nil {
		t.Fatalf("Trigger: %v", err)
	}
	waitForBuildCondition(t, "the build to finish", func() bool {
		current, err := manager.Job(ctx, job.ID)
		return err == nil && current != nil && current.Phase == contracts.BuildDone
	})

	if len(catalog.synced) != 1 || catalog.synced[0] != "repo" {
		t.Fatalf("synced = %v, want the built repository", catalog.synced)
	}
}
