package pipeline

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

// TestSettleHookFailureIsRecordedOnThePipeline pins the error contract.
//
// Build and deploy succeeded, but the route is not usable yet. The failed
// pipeline retains the artifact so retry republishes without rebuilding.
func TestSettleHookFailureIsRecordedOnThePipeline(t *testing.T) {
	ctx := context.Background()
	builds := newFakePipelineBuilds()
	deployments := &fakePipelineDeployments{result: contracts.Deployment{ID: "dep-1", State: contracts.DeploymentHealthy}}
	manager := NewManager(Options{
		Store:        newPipelineTestStore(t),
		Builds:       builds,
		Deployments:  deployments,
		PollInterval: 2 * time.Millisecond,
		OnSettled: func(context.Context, contracts.Pipeline, *contracts.Deployment) error {
			return errors.New("gateway is unreachable")
		},
	})

	pipeline, err := manager.Trigger(ctx, TriggerOptions{RepoID: "repo", McpID: "mcp"})
	if err != nil {
		t.Fatalf("Trigger: %v", err)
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
	builds.complete(buildID, "20250907-193312")

	waitForPipelineCondition(t, "the settle hook failure to be recorded", func() bool {
		current, err := manager.Get(ctx, pipeline.ID)
		return err == nil && current != nil &&
			(current.Phase == contracts.PipelineDone || current.Phase == contracts.PipelineFailed) &&
			strings.Contains(current.Error, "gateway is unreachable")
	})
	current, err := manager.Get(ctx, pipeline.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if current.Phase != contracts.PipelineFailed {
		t.Fatalf("phase = %q, want failed until the route is published", current.Phase)
	}
	if !strings.Contains(current.Error, "发布路由失败") || !strings.Contains(current.Error, "gateway is unreachable") {
		t.Fatalf("error = %q, want the settle failure recorded", current.Error)
	}
	retried, err := manager.Retry(ctx, pipeline.ID)
	if err != nil || retried == nil || retried.ID == pipeline.ID {
		t.Fatalf("Retry() = %+v, %v", retried, err)
	}
	waitForPipelineCondition(t, "retried route publication", func() bool {
		current, err := manager.Get(ctx, retried.ID)
		return err == nil && current != nil && current.Phase == contracts.PipelineFailed && current.Error != ""
	})
	if len(builds.triggeredIDs()) != 1 || deployments.callCount() != 2 {
		t.Fatalf("route retry rebuilt or skipped deployment: builds=%v deploys=%d", builds.triggeredIDs(), deployments.callCount())
	}
}
