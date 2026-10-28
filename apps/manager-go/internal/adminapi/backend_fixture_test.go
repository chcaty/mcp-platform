package adminapi

import (
	"context"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/deploy"
	"github.com/mcp-platform/manager/internal/pipeline"
	"github.com/mcp-platform/manager/internal/runtime"
)

// fakeDriver stands in for the docker runtime driver.
type fakeDriver struct{}

func (fakeDriver) Kind() string { return "docker" }

func (fakeDriver) Deploy(context.Context, runtime.DeployInput) (runtime.DeployResult, error) {
	return runtime.DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.9:8000"}, nil
}

func (fakeDriver) Remove(context.Context, string, runtime.RemoveOptions) error { return nil }

func (fakeDriver) Status(context.Context, string) (runtime.Status, error) {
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
type pipelineDeployments struct{ manager *deploy.Manager }

func (a pipelineDeployments) Deploy(ctx context.Context, options pipeline.PipelineDeployOptions) (*contracts.Deployment, error) {
	return a.manager.Deploy(ctx, deploy.Request{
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
