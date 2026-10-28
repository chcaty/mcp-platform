package build

import (
	"context"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestBuildPipIndexSelectionOverridesProjectValue(t *testing.T) {
	ctx := context.Background()
	catalog := newFakeCatalog()
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{
		RepoID: "repo", ID: "mcp", Commit: "reviewed-commit",
		ImageRepository: "registry.test/mcp",
		Build:           contracts.McpBuildSpec{BuildArgs: map[string]string{"PIP_INDEX_URL": "https://project.example/simple", "OTHER": "kept"}},
	}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{Spec: contracts.RepositorySpec{ID: "repo", URL: "https://example.test/repo.git"}}
	executor := &fakeExecutor{result: ExecutionResult{Digest: "sha256:" + strings.Repeat("b", 64)}}
	manager := NewManager(ManagerOptions{Store: newBuildStore(t), Catalog: catalog, Executor: executor})
	if _, err := manager.TriggerWithPreset(ctx, "repo", "mcp", "", "unknown"); err == nil {
		t.Fatal("unknown preset should be rejected before queueing")
	}
	job, err := manager.TriggerWithPreset(ctx, "repo", "mcp", "", "official")
	if err != nil {
		t.Fatal(err)
	}
	waitForBuildCondition(t, "selected PyPI build", func() bool {
		current, err := manager.Job(ctx, job.ID)
		return err == nil && current != nil && current.Phase == contracts.BuildDone
	})
	current, err := manager.Job(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.PipIndexPreset != "official" || current.PipIndexSource != "selection" || current.PipIndexURL != "https://pypi.org/simple" {
		t.Fatalf("build did not record selected source: %+v", current)
	}
	if len(current.Checks) != 3 || current.Checks[0].ID != "source" || current.Checks[1].ID != "configuration" || current.Checks[2].ID != "image" {
		t.Fatalf("build checks were not recorded: %+v", current.Checks)
	}
	inputs := executor.inputs()
	if len(inputs) != 1 || inputs[0].BuildArgs["PIP_INDEX_URL"] != "https://pypi.org/simple" || inputs[0].BuildArgs["OTHER"] != "kept" {
		t.Fatalf("build args did not preserve project settings: %+v", inputs)
	}
}

func TestBuildUsesStandardPipIndexEnvironmentByDefault(t *testing.T) {
	t.Setenv("PIP_INDEX_URL", "https://internal.example/simple")
	ctx := context.Background()
	catalog := newFakeCatalog()
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{RepoID: "repo", ID: "mcp", Commit: "reviewed-commit", ImageRepository: "registry.test/mcp"}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{Spec: contracts.RepositorySpec{ID: "repo", URL: "https://example.test/repo.git"}}
	executor := &fakeExecutor{result: ExecutionResult{Digest: "sha256:" + strings.Repeat("b", 64)}}
	manager := NewManager(ManagerOptions{Store: newBuildStore(t), Catalog: catalog, Executor: executor})
	job, err := manager.Trigger(ctx, "repo", "mcp", "")
	if err != nil {
		t.Fatal(err)
	}
	waitForBuildCondition(t, "environment PyPI source", func() bool {
		current, err := manager.Job(ctx, job.ID)
		return err == nil && current != nil && current.Phase == contracts.BuildDone
	})
	inputs := executor.inputs()
	if len(inputs) != 1 || inputs[0].BuildArgs["PIP_INDEX_URL"] != "https://internal.example/simple" {
		t.Fatalf("build did not use pip's standard environment name: %+v", inputs)
	}
}

func TestBuildWithoutValidDigestFails(t *testing.T) {
	ctx := context.Background()
	catalog := newFakeCatalog()
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{RepoID: "repo", ID: "mcp", Commit: "reviewed-commit", ImageRepository: "registry.test/mcp"}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{Spec: contracts.RepositorySpec{ID: "repo", URL: "https://example.test/repo.git"}}
	manager := NewManager(ManagerOptions{Store: newBuildStore(t), Catalog: catalog, Executor: &fakeExecutor{missingDigest: true}})
	job, err := manager.Trigger(ctx, "repo", "mcp", "")
	if err != nil {
		t.Fatal(err)
	}
	waitForBuildCondition(t, "missing digest failure", func() bool {
		current, err := manager.Job(ctx, job.ID)
		return err == nil && current != nil && current.Phase == contracts.BuildFailed
	})
	current, err := manager.Job(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Digest != "" || len(current.Checks) != 3 || current.Checks[2].ID != "build" || current.Checks[2].Status != "failed" {
		t.Fatalf("missing digest was not rejected: %+v", current)
	}
}
