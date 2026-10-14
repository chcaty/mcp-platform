package pipeline

import (
	"context"
	"errors"
	"github.com/mcp-platform/contracts"
	"strings"
	"testing"
	"time"
)

func TestPipelineListReturnsNewestFirst(t *testing.T) {
	ctx := context.Background()
	store := newPipelineTestStore(t)
	if _, err := store.Load(ctx); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if _, err := store.Mutate(ctx, func(document *PipelinesDocument) error {
		document.Pipelines["older"] = contracts.Pipeline{ID: "older", Phase: contracts.PipelineDone, CreatedAt: "2025-01-01T00:00:00.000Z"}
		document.Pipelines["newer"] = contracts.Pipeline{ID: "newer", Phase: contracts.PipelineDone, CreatedAt: "2025-02-01T00:00:00.000Z"}
		return nil
	}); err != nil {
		t.Fatalf("Mutate() error = %v", err)
	}
	manager := NewManager(Options{Store: store})
	pipelines, err := manager.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(pipelines) != 2 || pipelines[0].ID != "newer" || pipelines[1].ID != "older" {
		t.Fatalf("List() = %+v, want newer first", pipelines)
	}
	if _, err := manager.Get(ctx, "missing"); err != nil {
		t.Fatalf("Get() on a missing pipeline error = %v", err)
	}
	missing, err := manager.Get(ctx, "missing")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if missing != nil {
		t.Fatalf("Get() on a missing pipeline = %+v, want nil", missing)
	}
}

func TestNormalizePipelinesDocument(t *testing.T) {
	normalized := NormalizePipelinesDocument(PipelinesDocument{})
	if normalized.Version != 1 {
		t.Fatalf("version = %d, want 1", normalized.Version)
	}
	if normalized.Pipelines == nil {
		t.Fatal("pipelines map is nil, want an empty map")
	}
	normalized = NormalizePipelinesDocument(PipelinesDocument{Version: 4, Pipelines: map[string]contracts.Pipeline{"a": {ID: "a"}}})
	if normalized.Version != 1 || len(normalized.Pipelines) != 1 {
		t.Fatalf("normalized = %+v, want version 1 with the existing pipelines", normalized)
	}
}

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
