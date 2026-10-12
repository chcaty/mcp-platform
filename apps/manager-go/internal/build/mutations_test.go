package build

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

// The optional entity path is promoted from DocStore. A hot call accidentally
// falling back to bulk Mutate fails this test instead of silently regressing.
type buildEntityOnlyStore struct {
	*database.DocStore[BuildsDocument]
}

func (s *buildEntityOnlyStore) Mutate(context.Context, func(*BuildsDocument) error) (BuildsDocument, error) {
	return BuildsDocument{}, errors.New("hot build path used full-document Mutate")
}
func TestBuildTriggerAndPhaseWritesUseEntityMutation(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "jobs.json")
	store := &buildEntityOnlyStore{database.NewFileDocStore(path, CreateDefaultBuilds, NormalizeBuildsDocument)}
	catalog := newFakeCatalog()
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{RepoID: "repo", ID: "mcp", Commit: "abc123", ImageRepository: "registry.example.test/mcp"}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{Spec: contracts.RepositorySpec{ID: "repo", URL: "https://example.test/repo.git"}}
	manager := NewManager(ManagerOptions{Store: store, Catalog: catalog, Executor: &fakeExecutor{}, LogDirectory: t.TempDir()})
	job, err := manager.Trigger(ctx, "repo", "mcp", "")
	if err != nil {
		t.Fatal(err)
	}
	waitForBuildCondition(t, "entity-backed phase transitions to finish", func() bool {
		current, err := manager.Job(ctx, job.ID)
		return err == nil && current != nil && current.Phase == contracts.BuildDone
	})
	loaded, err := database.NewFileDocStore(path, CreateDefaultBuilds, NormalizeBuildsDocument).Load(ctx)
	if err != nil || loaded.Jobs[job.ID].Phase != contracts.BuildDone {
		t.Fatalf("durable phases=%+v %v", loaded, err)
	}
	current, err := manager.Job(ctx, job.ID)
	if err != nil || current.Commit != "abc123" || current.FinishedAt == "" {
		t.Fatalf("phases=%+v %v", current, err)
	}
}
