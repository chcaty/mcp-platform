package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/buildkitexec"
	"github.com/mcp-platform/manager/internal/deploy"
	"github.com/mcp-platform/manager/internal/pipeline"
	sourcecatalog "github.com/mcp-platform/manager/internal/source/catalog"
)

// --- Build executor adapters ---------------------------------------------

// buildExecutorAdapter adapts the BuildKit executor to
// the language-neutral build.Executor port.
//
// Repository builds use an independent snapshot pinned to the recorded commit.
type buildExecutorAdapter struct {
	executor buildkitexec.Executor
	catalog  *sourcecatalog.Service
	logger   *slog.Logger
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
	result, err := a.executor.Build(ctx, buildkitexec.Input{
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

// runtimeControlBuildExecutor adapts the BuildKit executor to the Runtime
// Control protocol, whose build request is the JSON form of the TypeScript
// BuildExecutionInput.
type runtimeControlBuildExecutor struct {
	executor buildkitexec.Executor
	catalog  *sourcecatalog.Service
	logger   *slog.Logger
}

// runtimeControlBuildRequest is the wire form of one build request.
type runtimeControlBuildRequest struct {
	RepositoryID     string            `json:"repositoryId"`
	RepositoryURL    string            `json:"repositoryUrl"`
	Commit           string            `json:"commit"`
	Authentication   string            `json:"authentication"`
	Username         string            `json:"username"`
	SecretRef        string            `json:"secretRef"`
	Subdirectory     string            `json:"subdirectory"`
	Context          string            `json:"context"`
	Dockerfile       string            `json:"dockerfile"`
	Builder          string            `json:"builder"`
	ImageRepository  string            `json:"imageRepository"`
	Tags             []string          `json:"tags"`
	BuildArgs        map[string]string `json:"buildArgs"`
	PushRetries      int               `json:"pushRetries"`
	PushRetryDelayMs int               `json:"pushRetryDelayMs"`
}

// Probe reports whether the configured builder is usable, in the protocol's
// BuildkitStatus shape ({builder, status, detail, error}).
func (a runtimeControlBuildExecutor) Probe(ctx context.Context) (map[string]any, error) {
	status, err := a.executor.Status(ctx)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"builder": status.Builder, "status": "ok"}
	if !status.Available {
		payload["status"] = "error"
		if status.Error != "" {
			payload["error"] = status.Error
		}
		return payload, nil
	}
	if status.Detail != "" {
		payload["detail"] = status.Detail
	}
	return payload, nil
}

// Build runs one image build requested by a Runtime Agent.
func (a runtimeControlBuildExecutor) Build(ctx context.Context, request map[string]any, onLog func(string)) (map[string]any, error) {
	raw, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	var input runtimeControlBuildRequest
	if err := json.Unmarshal(raw, &input); err != nil {
		return nil, fmt.Errorf("invalid build request: %w", err)
	}
	contextDir, cleanup, err := prepareBuildContext(ctx, a.catalog, input.RepositoryID, input.RepositoryURL, input.Commit, input.Subdirectory, input.Context)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	result, err := a.executor.Build(ctx, buildkitexec.Input{
		ContextDir: contextDir,
		Dockerfile: input.Dockerfile,
		Image:      input.ImageRepository,
		Tags:       input.Tags,
		BuildArgs:  input.BuildArgs,
		OnLog:      onLog,
	})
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
	return a.manager.Deploy(ctx, deploy.Request{
		RepoID:       options.RepoID,
		McpID:        options.McpID,
		Tag:          options.Tag,
		Digest:       options.Digest,
		Manifest:     options.Manifest,
		DeployID:     options.DeployID,
		Resources:    options.Resources,
		EnvOverrides: options.EnvOverrides,
		VolumeSizes:  options.VolumeSizes,
		Resume:       options.Resume,
	})
}

// Get returns one deployment, or nil when it is unknown.
func (a pipelineDeploymentsAdapter) Get(ctx context.Context, id string) (*contracts.Deployment, error) {
	return a.manager.Get(ctx, id)
}
