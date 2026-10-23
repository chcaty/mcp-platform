package control

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/pipeline"
	"github.com/mcp-platform/manager/internal/runtime"
)

type fakeBuildExecutor struct{}

func (fakeBuildExecutor) Probe(context.Context) (build.BuildkitStatus, error) {
	return build.BuildkitStatus{Builder: "fake-builder", Status: build.BuildkitOK, Detail: "driver: docker-container · status: running"}, nil
}

func (fakeBuildExecutor) Build(_ context.Context, _ build.ExecutionInput, onLog func(string)) (build.ExecutionResult, error) {
	if onLog != nil {
		onLog("fake build complete")
	}
	return build.ExecutionResult{Digest: "sha256:" + strings.Repeat("0", 64)}, nil
}

// fakeDriver stands in for the docker runtime driver.
type fakeDriver struct{}

func (fakeDriver) Kind() string { return "docker" }

func (fakeDriver) Deploy(context.Context, runtime.DeployInput) (runtime.DeployResult, error) {
	return runtime.DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.9:8000"}, nil
}

func (fakeDriver) Remove(context.Context, string, runtime.RemoveOptions) error { return nil }

func (fakeDriver) Status(context.Context, string) (runtime.RuntimeStatus, error) {
	return runtime.StatusHealthy, nil
}

func (fakeDriver) Logs(context.Context, string, runtime.LogsOptions) (runtime.LogsResult, error) {
	return runtime.LogsResult{Lines: []string{"container line one", "container line two"}, Missing: false}, nil
}

func (fakeDriver) ListPods(context.Context, string, contracts.McpRuntimeSpec) ([]contracts.DeploymentPod, error) {
	return nil, nil
}

// pipelineDeployments adapts *runtime.DeploymentManager to the Manager's
// PipelineDeployments port, exactly like the composition root does.
type pipelineDeployments struct{ manager *runtime.DeploymentManager }

func (a pipelineDeployments) Deploy(ctx context.Context, options pipeline.PipelineDeployOptions) (*contracts.Deployment, error) {
	return a.manager.Deploy(ctx, runtime.DeployOptions{
		RepoID:       options.RepoID,
		McpID:        options.McpID,
		Tag:          options.Tag,
		Digest:       options.Digest,
		Manifest:     options.Manifest,
		DeployID:     options.DeployID,
		Resources:    options.Resources,
		EnvOverrides: options.EnvOverrides,
	})
}

func (a pipelineDeployments) Get(ctx context.Context, id string) (*contracts.Deployment, error) {
	return a.manager.Get(ctx, id)
}

// fakeCatalog answers the repository lookups the build and deploy managers
// need. It never touches git.
type fakeCatalog struct{}

func (fakeCatalog) Sync(context.Context, []string) error { return nil }

func (f fakeCatalog) ResolveMCPAtRef(ctx context.Context, repoID, mcpID, _ string) (*contracts.CatalogMcp, error) {
	return f.FindMCP(ctx, repoID, mcpID)
}

func (fakeCatalog) FindMCP(_ context.Context, repoID, mcpID string) (*contracts.CatalogMcp, error) {
	if repoID == "repo-1" && mcpID == "svc-1" {
		return &contracts.CatalogMcp{
			RepoID: repoID, ID: mcpID, DisplayName: "svc-1",
			ImageRepository: "127.0.0.1:5000/mcp/svc-1",
		}, nil
	}
	return nil, nil
}

func (fakeCatalog) CheckoutDirectory(repoID string) string { return filepath.Join("checkouts", repoID) }

func (fakeCatalog) Get(_ context.Context, repoID string) (*contracts.CatalogEntryView, error) {
	if repoID == "repo-1" {
		return &contracts.CatalogEntryView{Spec: seededRepositorySpec()}, nil
	}
	return nil, nil
}

// --- seeded documents ----------------------------------------------------
