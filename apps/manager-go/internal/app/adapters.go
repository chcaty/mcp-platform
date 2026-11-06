package app

import (
	"context"
	"fmt"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/build/buildkit"
	"github.com/mcp-platform/manager/internal/deploy"
	"github.com/mcp-platform/manager/internal/foundation/jsonvalue"
	"github.com/mcp-platform/manager/internal/pipeline"
	sourcecatalog "github.com/mcp-platform/manager/internal/source/catalog"
)

// --- Build executor adapters ---------------------------------------------

// buildExecutorAdapter adapts the BuildKit executor to
// the language-neutral build.Executor port.
//
// Repository builds use an independent snapshot pinned to the recorded commit.
type buildExecutorAdapter struct {
	executor buildkit.Executor
	catalog  *sourcecatalog.Service
}

// Probe reports whether the configured builder is usable.
func (a buildExecutorAdapter) Probe(ctx context.Context) (build.BuildkitStatus, error) {
	status, err := a.executor.Status(ctx)
	if err != nil {
		return build.BuildkitStatus{}, err
	}
	// The executor reports availability; the API reports the contract the
	// Console reads. An unavailable builder is a normal "error" reading with a
	// reason, not a failed probe: the Settings page still has to render it.
	mapped := build.BuildkitStatus{Builder: status.Builder, Status: build.BuildkitError, Error: status.Error}
	if status.Available {
		mapped.Status = build.BuildkitOK
		mapped.Detail = status.Detail
	}
	return mapped, nil
}

// Build runs one image build.
func (a buildExecutorAdapter) Build(ctx context.Context, input build.ExecutionInput, onLog func(string)) (build.ExecutionResult, error) {
	contextDir, cleanup, err := prepareBuildContext(ctx, a.catalog, input.RepositoryID, input.RepositoryURL, input.Commit, input.Subdirectory, input.Context)
	if err != nil {
		return build.ExecutionResult{}, err
	}
	defer cleanup()
	result, err := a.executor.Build(ctx, buildkit.Input{
		ContextDir: contextDir,
		Dockerfile: input.Dockerfile,
		Image:      input.ImageRepository,
		Tags:       input.Tags,
		BuildArgs:  input.BuildArgs,
		OnLog:      onLog,
	})
	if err != nil {
		return build.ExecutionResult{}, err
	}
	return build.ExecutionResult{Digest: result.Digest}, nil
}

// runtimeControlBuildExecutor exposes the same builder to the runtime agent.
type runtimeControlBuildExecutor struct{ buildExecutorAdapter }

func (a runtimeControlBuildExecutor) Probe(ctx context.Context) (map[string]any, error) {
	status, err := a.buildExecutorAdapter.Probe(ctx)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"builder": status.Builder, "status": status.Status}
	if status.Status == build.BuildkitError && status.Error != "" {
		payload["error"] = status.Error
	}
	if status.Detail != "" {
		payload["detail"] = status.Detail
	}
	return payload, nil
}

func (a runtimeControlBuildExecutor) Build(ctx context.Context, request map[string]any, onLog func(string)) (map[string]any, error) {
	var input build.ExecutionInput
	if err := jsonvalue.Decode(request, &input); err != nil {
		return nil, fmt.Errorf("invalid build request: %w", err)
	}
	result, err := a.buildExecutorAdapter.Build(ctx, input, onLog)
	if err != nil {
		return nil, err
	}
	return map[string]any{"digest": result.Digest}, nil
}

// --- Pipeline deployment adapter -----------------------------------------

// pipelineDeploymentsAdapter adapts the deployment manager to the pipeline's
// own deploy-options type. The pipeline declares its port with a reduced option
// struct so it does not import internal/runtime.
type pipelineDeploymentsAdapter struct {
	manager *deploy.Manager
}

// Deploy builds and starts (or resumes) one MCP instance.
func (a pipelineDeploymentsAdapter) Deploy(ctx context.Context, options pipeline.DeploymentRequest) (*contracts.Deployment, error) {
	return a.manager.Deploy(ctx, deploy.Request(options))
}

// Get returns one deployment, or nil when it is unknown.
func (a pipelineDeploymentsAdapter) Get(ctx context.Context, id string) (*contracts.Deployment, error) {
	return a.manager.Get(ctx, id)
}
