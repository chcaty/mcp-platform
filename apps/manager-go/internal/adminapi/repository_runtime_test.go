package adminapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/accounts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/catalog"
	"github.com/mcp-platform/manager/internal/control"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/runtime"
	"github.com/mcp-platform/manager/internal/testfixture"
)

func repositoryRuntimeFixture(t *testing.T) *apiFixture {
	t.Helper()
	f := newAPIFixture(t, false)
	spec := testfixture.Repository()
	spec.Enabled = true
	mcp := contracts.CatalogMcp{ID: "svc-1", RepoID: "repo-1", Commit: "head", SourceRevision: "source"}
	f.configure(func(options *control.Options) {
		options.Catalog = catalog.New(catalog.Options{
			Root: filepath.Join(t.TempDir(), "repositories"),
			Store: database.NewFileDocStore("", func() catalog.CatalogDocument {
				return catalog.CatalogDocument{Repositories: map[string]contracts.RepositorySpec{"repo-1": spec}, Checkouts: map[string]catalog.CatalogEntry{
					"repo-1": {Spec: spec, Checkout: &contracts.RepositoryCheckout{Commit: "head"}, Mcps: map[string]contracts.CatalogMcp{"svc-1": mcp, "svc-2": {ID: "svc-2", RepoID: "repo-1"}}},
				}}
			}, catalog.NormalizeCatalogDocument),
		})
	})
	digest := "sha256:" + strings.Repeat("a", 64)
	jobs := map[string]contracts.BuildJob{"quiet": {ID: "quiet", RepoID: "repo-1", McpID: "svc-1", Phase: contracts.BuildDone, Commit: "old-head", SourceRevision: "source", CreatedAt: "2020", ImageRepository: "registry.test/svc-1", Tag: "old", Digest: digest}}
	for i := 0; i < 70; i++ {
		id := fmt.Sprintf("job-%03d", i)
		jobs[id] = contracts.BuildJob{ID: id, RepoID: "repo-1", McpID: "svc-2", Phase: contracts.BuildFailed, CreatedAt: "2026"}
	}
	f.configure(func(options *control.Options) {
		options.Builds = build.NewManager(build.ManagerOptions{Store: database.NewFileDocStore("", func() build.BuildsDocument { return build.BuildsDocument{Jobs: jobs} }, nil)})
	})
	f.configure(func(options *control.Options) {
		options.Deployments = runtime.NewDeploymentManager(runtime.DeploymentManagerOptions{Store: database.NewFileDocStore("", func() runtime.DeploymentsDocument {
			return runtime.DeploymentsDocument{Deployments: map[string]contracts.Deployment{
				"quiet":  {ID: "quiet", RepoID: "repo-1", McpID: "svc-1", State: contracts.DeploymentHealthy, Image: "registry.test/svc-1:old", Digest: digest, ManifestCommit: "old-head"},
				"hidden": {ID: "hidden", RepoID: "repo-1", McpID: "svc-2", State: contracts.DeploymentStarting},
			}}
		}, nil)})
	})
	return f
}

func TestRepositoryRuntimeUsesCompleteHistoryAndImmutableSource(t *testing.T) {
	f := repositoryRuntimeFixture(t)
	w := do(t, f.api, http.MethodGet, "/api/repositories/repo-1/runtime", "")
	var result apiRepositoryRuntime
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusOK || result.BuildCount != 71 || result.DeploymentCount != 2 || !result.HasActiveJobs {
		t.Fatalf("%d: %s", w.Code, w.Body.String())
	}
	if result.SourceCommit != "head" || result.Summary.CurrentBuilds != 1 || result.Summary.CurrentDeployments != 1 || len(result.Services) != 2 {
		t.Fatalf("summary: %+v", result)
	}
	quiet := result.Services[0]
	if quiet.McpID != "svc-1" || quiet.CurrentBuild == nil || quiet.CurrentBuild.ID != "quiet" || quiet.DeploymentSourceState != "current" {
		t.Fatalf("old service lost: %+v", quiet)
	}
	// Changing the manifest commit is insufficient to claim a reused tag's image.
	instance, err := f.plane.Deployments().Get(context.Background(), "quiet")
	if err != nil || instance == nil {
		t.Fatal(err)
	}
	instance.Digest = ""
	f.configure(func(options *control.Options) {
		options.Deployments = runtime.NewDeploymentManager(runtime.DeploymentManagerOptions{Store: database.NewFileDocStore("", func() runtime.DeploymentsDocument {
			return runtime.DeploymentsDocument{Deployments: map[string]contracts.Deployment{"quiet": *instance}}
		}, nil)})
	})
	w = do(t, f.api, http.MethodGet, "/api/repositories/repo-1/runtime", "")
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Summary.CurrentDeployments != 0 || result.Summary.UnknownDeployments != 1 {
		t.Fatalf("mutable tag presented as verified: %+v", result.Summary)
	}
}

func TestRepositoryRuntimeDoesNotLeakProjectHistory(t *testing.T) {
	f := repositoryRuntimeFixture(t)
	f.api.accounts = &accounts.Service{}
	w := scopedSecretRequest(f.api, accounts.RoleProject, http.MethodGet, "/api/repositories/repo-1/runtime", "")
	var result apiRepositoryRuntime
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusOK || result.BuildCount != 1 || result.DeploymentCount != 1 || result.HasActiveJobs || len(result.Services) != 1 {
		t.Fatalf("%d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "svc-2") || strings.Contains(w.Body.String(), "hidden") {
		t.Fatal("foreign service exposed in summary")
	}
	f.configure(func(options *control.Options) { options.Hosting.Capabilities.Repositories = false })
	if w := scopedSecretRequest(f.api, accounts.RoleProject, http.MethodGet, "/api/repositories/repo-1/runtime", ""); w.Code != http.StatusConflict {
		t.Fatalf("disabled hosting: %d %s", w.Code, w.Body.String())
	}
}
