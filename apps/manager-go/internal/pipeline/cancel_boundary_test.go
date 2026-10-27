package pipeline

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/lifecycle"
)

func TestPipelineCancelAfterDeploymentStartsPreservesExecution(t *testing.T) {
	ctx := context.Background()
	builds := newFakePipelineBuilds()
	builds.autoCompleteTag = "built"
	deployments := &fakePipelineDeployments{started: make(chan struct{}, 1), gate: make(chan struct{}), result: contracts.Deployment{ID: "d", State: contracts.DeploymentHealthy}}
	manager := NewManager(Options{Store: newPipelineTestStore(t), Builds: builds, Deployments: deployments})
	var release sync.Once
	t.Cleanup(func() {
		release.Do(func() { close(deployments.gate) })
		waitForPipelineCondition(t, "deploying worker to exit", manager.queue.Idle)
	})
	p, err := manager.Trigger(ctx, TriggerOptions{RepoID: "repo", McpID: "mcp"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-deployments.started:
	case <-time.After(5 * time.Second):
		t.Fatal("deployment did not start")
	}
	if _, err := manager.Cancel(ctx, p.ID); !errors.Is(err, lifecycle.ErrNotCancelable) {
		t.Fatalf("cancel passed the deployment boundary: %v", err)
	}
	release.Do(func() { close(deployments.gate) })
	waitForPipelineCondition(t, "deployment to complete", manager.queue.Idle)
	if current, _ := manager.Get(ctx, p.ID); current.Phase != contracts.PipelineDone || current.Error != "" {
		t.Fatalf("rejected cancel stopped deployment: %+v", current)
	}
}

type delayedPipelineBuilds struct {
	*fakePipelineBuilds
	entered, release chan struct{}
}

func (b *delayedPipelineBuilds) TriggerWithID(ctx context.Context, id, repo, mcp, ref, preset string) (*contracts.BuildJob, error) {
	close(b.entered)
	<-b.release
	// Simulate a child commit succeeding while cancellation ends the handoff's
	// request. The parent must still find and stop this preallocated child id.
	return b.fakePipelineBuilds.TriggerWithID(context.WithoutCancel(ctx), id, repo, mcp, ref, preset)
}

func TestPipelineCancelDuringChildHandoffFindsCommittedChild(t *testing.T) {
	ctx := context.Background()
	builds := &delayedPipelineBuilds{fakePipelineBuilds: newFakePipelineBuilds(), entered: make(chan struct{}), release: make(chan struct{})}
	deployments := &fakePipelineDeployments{}
	manager := NewManager(Options{Store: newPipelineTestStore(t), Builds: builds, Deployments: deployments, PollInterval: time.Millisecond})
	var release sync.Once
	t.Cleanup(func() {
		release.Do(func() { close(builds.release) })
		waitForPipelineCondition(t, "handoff worker to exit", manager.queue.Idle)
	})
	p, err := manager.Trigger(ctx, TriggerOptions{RepoID: "repo", McpID: "mcp"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-builds.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("build handoff did not start")
	}
	before, _ := manager.Get(ctx, p.ID)
	if before.BuildID == "" {
		t.Fatal("child id was not recorded before dispatch")
	}
	if _, err := manager.Cancel(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	release.Do(func() { close(builds.release) })
	waitForPipelineCondition(t, "handoff cancellation to finish", manager.queue.Idle)
	child, _ := builds.Job(ctx, before.BuildID)
	parent, _ := manager.Get(ctx, p.ID)
	if child == nil || child.Phase != contracts.BuildCanceled || parent.Phase != contracts.PipelineCanceled || deployments.callCount() != 0 {
		t.Fatalf("handoff left orphan work: parent=%+v child=%+v", parent, child)
	}
}
