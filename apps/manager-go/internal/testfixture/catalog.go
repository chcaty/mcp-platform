package testfixture

import (
	"context"
	"path/filepath"

	"github.com/mcp-platform/contracts"
)

// Catalog answers the repository lookups the build and deploy managers
// need. It never touches git.
type Catalog struct{}

func (Catalog) Sync(context.Context, []string) error { return nil }

func (f Catalog) ResolveBuildSource(ctx context.Context, repoID, mcpID, ref string) (*contracts.CatalogMcp, string, error) {
	mcp, err := f.FindMCP(ctx, repoID, mcpID)
	if mcp == nil || err != nil {
		return nil, "", err
	}
	mcp.Commit = ref
	return mcp, Repository().URL, nil
}

func (Catalog) FindMCP(_ context.Context, repoID, mcpID string) (*contracts.CatalogMcp, error) {
	if repoID == "repo-1" && mcpID == "svc-1" {
		return &contracts.CatalogMcp{
			RepoID: repoID, ID: mcpID, DisplayName: "svc-1",
			ImageRepository: "127.0.0.1:5000/mcp/svc-1",
		}, nil
	}
	return nil, nil
}

func (Catalog) CheckoutDirectory(repoID string) string { return filepath.Join("checkouts", repoID) }

func (Catalog) Get(_ context.Context, repoID string) (*contracts.CatalogEntryView, error) {
	if repoID == "repo-1" {
		return &contracts.CatalogEntryView{Spec: Repository()}, nil
	}
	return nil, nil
}

// --- seeded documents ----------------------------------------------------
