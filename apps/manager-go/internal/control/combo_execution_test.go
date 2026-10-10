package control

import (
	"context"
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
	manager := NewComboManager(ComboOptions{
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
