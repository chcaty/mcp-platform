package pipeline

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestPipelineBuildTimeoutStopsBeforeDeployment(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	builds := newFakePipelineBuilds()
	deployments := &fakePipelineDeployments{}
	settled := make(chan pipelineSettledCall, 1)
	manager := NewManager(Options{
		Store: newPipelineTestStore(t), Builds: builds, Deployments: deployments,
		PollInterval: time.Millisecond,
		OnSettled: func(_ context.Context, pipeline contracts.Pipeline, deployment *contracts.Deployment) error {
			settled <- pipelineSettledCall{pipeline: pipeline, deployment: deployment}
			return nil
		},
	})
	manager.buildTimeout = time.Millisecond
	t.Cleanup(func() {
		waitForPipelineCondition(t, "timed-out pipeline worker to exit", manager.queue.Idle)
	})
	pipeline, err := manager.Trigger(ctx, TriggerOptions{RepoID: "repo", McpID: "mcp"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case call := <-settled:
		if call.pipeline.ID != pipeline.ID || call.pipeline.Phase != contracts.PipelineFailed || call.deployment != nil {
			t.Fatalf("timeout settled an unexpected pipeline: %#v", call)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pipeline did not settle after its build timeout")
	}
	current, err := manager.Get(ctx, pipeline.ID)
	if err != nil || current == nil {
		t.Fatalf("Get() after timeout: %v", err)
	}
	if current.Error != "构建失败：build timed out" || current.FinishedAt == "" || current.BuildID == "" {
		t.Fatalf("timeout failure was not persisted with its build ID: %#v", current)
	}
	if current.Tag != "" || current.DeploymentID != "" || deployments.callCount() != 0 {
		t.Fatal("timed-out build advanced to deployment")
	}
}

func TestPipelineRunsBuildThenDeploy(t *testing.T) {
	ctx := context.Background()
	builds := newFakePipelineBuilds()
	deployments := &fakePipelineDeployments{
		gate:   make(chan struct{}),
		result: contracts.Deployment{ID: "dep-1", State: contracts.DeploymentHealthy},
	}
	settled := make(chan pipelineSettledCall, 4)
	manager := NewManager(Options{
		Store:        newPipelineTestStore(t),
		Builds:       builds,
		Deployments:  deployments,
		PollInterval: 2 * time.Millisecond,
		Concurrency:  1,
		OnSettled: func(_ context.Context, pipeline contracts.Pipeline, deployment *contracts.Deployment) error {
			settled <- pipelineSettledCall{pipeline: pipeline, deployment: deployment}
			return nil
		},
	})

	pipeline, err := manager.Trigger(ctx, TriggerOptions{
		RepoID:       "repo",
		McpID:        "mcp",
		DeployID:     "instance-1",
		Resources:    &contracts.McpDockerResources{CPUs: 1.5, Memory: "512m"},
		EnvOverrides: contracts.DeploymentEnvOverrides{"LOG_LEVEL": {Kind: "literal", Value: "debug"}},
	})
	if err != nil {
		t.Fatalf("Trigger() error = %v", err)
	}
	if pipeline.Phase != contracts.PipelineQueued {
		t.Fatalf("Trigger() phase = %q, want queued", pipeline.Phase)
	}
	if pipeline.ID == "" {
		t.Fatal("Trigger() did not assign a pipeline id")
	}
	if pipeline.CreatedAt == "" {
		t.Fatal("Trigger() did not set createdAt")
	}

	// The pipeline moves to building before it triggers the build, so the phase
	// is already observable once the build exists.
	var buildID string
	waitForPipelineCondition(t, "the build to be triggered and recorded", func() bool {
		ids := builds.triggeredIDs()
		if len(ids) == 0 {
			return false
		}
		buildID = ids[0]
		// The fake records the id inside Trigger, but the pipeline persists it right
		// after Trigger returns. Waiting for the recorded id as well closes that
		// window, which is what made this test flaky.
		current, err := manager.Get(ctx, pipeline.ID)
		return err == nil && current.BuildID == buildID
	})
	current, err := manager.Get(ctx, pipeline.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if current.Phase != contracts.PipelineBuilding {
		t.Fatalf("phase = %q, want building", current.Phase)
	}
	if current.BuildID != buildID {
		t.Fatalf("buildId = %q, want %q", current.BuildID, buildID)
	}
	if deployments.callCount() != 0 {
		t.Fatal("the deployment started before the build finished")
	}

	builds.complete(buildID, "20250907-193312")
	waitForPipelineCondition(t, "the deployment to start", func() bool {
		return deployments.callCount() == 1
	})
	current, err = manager.Get(ctx, pipeline.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if current.Phase != contracts.PipelineDeploying {
		t.Fatalf("phase = %q, want deploying", current.Phase)
	}
	if current.Tag != "20250907-193312" {
		t.Fatalf("tag = %q, want the build tag", current.Tag)
	}
	options, ok := deployments.firstCall()
	if !ok {
		t.Fatal("no deploy call recorded")
	}
	if options.Resume {
		t.Fatal("a first-run pipeline must not deploy with resume semantics")
	}
	if options.RepoID != "repo" || options.McpID != "mcp" || options.Tag != "20250907-193312" || options.DeployID != "instance-1" {
		t.Fatalf("deploy options = %+v, want the pipeline target", options)
	}
	if options.Manifest == nil || options.Manifest.Commit != "test-commit" || options.Digest != "sha256:"+strings.Repeat("a", 64) {
		t.Fatalf("deploy options lost the build artifact: %+v", options)
	}
	if options.Resources == nil || options.Resources.CPUs != 1.5 || options.Resources.Memory != "512m" {
		t.Fatalf("deploy resources = %+v, want the pipeline overrides", options.Resources)
	}
	if options.EnvOverrides["LOG_LEVEL"].Value != "debug" {
		t.Fatalf("deploy env overrides = %+v, want the pipeline overrides", options.EnvOverrides)
	}

	close(deployments.gate)
	waitForPipelineCondition(t, "the pipeline to finish", func() bool {
		current, err := manager.Get(ctx, pipeline.ID)
		return err == nil && current != nil && current.Phase == contracts.PipelineDone
	})
	current, err = manager.Get(ctx, pipeline.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if current.DeploymentID != "dep-1" {
		t.Fatalf("deploymentId = %q, want dep-1", current.DeploymentID)
	}
	if current.FinishedAt == "" {
		t.Fatal("finished pipeline has no finishedAt")
	}
	if current.Error != "" {
		t.Fatalf("finished pipeline error = %q, want empty", current.Error)
	}

	select {
	case call := <-settled:
		if call.pipeline.ID != pipeline.ID || call.pipeline.Phase != contracts.PipelineDone {
			t.Fatalf("OnSettled received %+v, want the done pipeline", call.pipeline)
		}
		if call.deployment == nil || call.deployment.ID != "dep-1" {
			t.Fatalf("OnSettled deployment = %+v, want dep-1", call.deployment)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("OnSettled was not called")
	}
}

func TestPipelineFailsWhenBuildFails(t *testing.T) {
	ctx := context.Background()
	builds := newFakePipelineBuilds()
	deployments := &fakePipelineDeployments{result: contracts.Deployment{ID: "dep-1", State: contracts.DeploymentHealthy}}
	settled := make(chan pipelineSettledCall, 4)
	manager := NewManager(Options{
		Store:        newPipelineTestStore(t),
		Builds:       builds,
		Deployments:  deployments,
		PollInterval: 2 * time.Millisecond,
		OnSettled: func(_ context.Context, pipeline contracts.Pipeline, deployment *contracts.Deployment) error {
			settled <- pipelineSettledCall{pipeline: pipeline, deployment: deployment}
			return nil
		},
	})

	pipeline, err := manager.Trigger(ctx, TriggerOptions{RepoID: "repo", McpID: "mcp"})
	if err != nil {
		t.Fatalf("Trigger() error = %v", err)
	}
	var buildID string
	waitForPipelineCondition(t, "the build to be triggered", func() bool {
		ids := builds.triggeredIDs()
		if len(ids) == 0 {
			return false
		}
		buildID = ids[0]
		return true
	})
	builds.fail(buildID, "buildkit exploded")

	waitForPipelineCondition(t, "the pipeline to fail", func() bool {
		current, err := manager.Get(ctx, pipeline.ID)
		return err == nil && current != nil && current.Phase == contracts.PipelineFailed
	})
	current, err := manager.Get(ctx, pipeline.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if current.Error != "构建失败：buildkit exploded" {
		t.Fatalf("error = %q, want the build failure", current.Error)
	}
	if current.FinishedAt == "" {
		t.Fatal("failed pipeline has no finishedAt")
	}
	if current.Tag != "" || current.DeploymentID != "" {
		t.Fatalf("failed pipeline kept a tag/deployment: %+v", current)
	}
	if deployments.callCount() != 0 {
		t.Fatal("a failed build must not deploy")
	}

	select {
	case call := <-settled:
		if call.pipeline.Phase != contracts.PipelineFailed {
			t.Fatalf("OnSettled phase = %q, want failed", call.pipeline.Phase)
		}
		if call.deployment != nil {
			t.Fatalf("OnSettled deployment = %+v, want nil", call.deployment)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("OnSettled was not called")
	}
}

func TestPipelineFailsWhenDeploymentFails(t *testing.T) {
	ctx := context.Background()
	builds := newFakePipelineBuilds()
	deployments := &fakePipelineDeployments{result: contracts.Deployment{ID: "dep-1", State: contracts.DeploymentError, Error: "port in use"}}
	manager := NewManager(Options{
		Store:        newPipelineTestStore(t),
		Builds:       builds,
		Deployments:  deployments,
		PollInterval: 2 * time.Millisecond,
	})

	pipeline, err := manager.Trigger(ctx, TriggerOptions{RepoID: "repo", McpID: "mcp"})
	if err != nil {
		t.Fatalf("Trigger() error = %v", err)
	}
	var buildID string
	waitForPipelineCondition(t, "the build to be triggered", func() bool {
		ids := builds.triggeredIDs()
		if len(ids) == 0 {
			return false
		}
		buildID = ids[0]
		return true
	})
	builds.complete(buildID, "tag-1")

	waitForPipelineCondition(t, "the pipeline to fail", func() bool {
		current, err := manager.Get(ctx, pipeline.ID)
		return err == nil && current != nil && current.Phase == contracts.PipelineFailed
	})
	current, err := manager.Get(ctx, pipeline.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if current.Error != "部署失败：port in use" {
		t.Fatalf("error = %q, want the deployment failure", current.Error)
	}
	if current.Tag != "tag-1" {
		t.Fatalf("tag = %q, want the produced tag to be kept", current.Tag)
	}
}
