package pipeline

import (
	"context"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestTimedOutPipelineWaitsForChildExitBeforeRetry(t *testing.T) {
	ctx := context.Background()
	builds := &cancelPipelineBuilds{fakePipelineBuilds: newFakePipelineBuilds(), canceled: make(chan string, 2)}
	deployments := &fakePipelineDeployments{}
	settled := make(chan contracts.Pipeline, 1)
	manager := NewManager(Options{Store: newPipelineTestStore(t), Builds: builds, Deployments: deployments, PollInterval: time.Millisecond,
		OnSettled: func(_ context.Context, p contracts.Pipeline, _ *contracts.Deployment) error { settled <- p; return nil },
	})
	manager.buildTimeout = time.Millisecond
	t.Cleanup(func() {
		builds.mu.Lock()
		for _, job := range builds.jobs {
			job.Phase = contracts.BuildCanceled
		}
		builds.mu.Unlock()
		manager.StopWork()
		_ = manager.WaitWork(ctx)
	})
	p, err := manager.Trigger(ctx, TriggerOptions{RepoID: "repo", McpID: "mcp"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-builds.canceled:
	case <-time.After(time.Second):
		t.Fatal("timed-out pipeline left its child running")
	}
	current, _ := manager.Get(ctx, p.ID)
	if current.Phase != contracts.PipelineFailing || current.FinishedAt != "" {
		t.Fatalf("failure was finalized before child exit: %+v", current)
	}
	if retry, err := manager.Retry(ctx, p.ID); err != nil || retry.ID != p.ID {
		t.Fatalf("retry overlapped the old child: %+v %v", retry, err)
	}
	builds.mu.Lock()
	builds.jobs[p.BuildID].Phase = contracts.BuildCanceled
	builds.mu.Unlock()
	select {
	case result := <-settled:
		if result.Phase != contracts.PipelineFailed || result.Error != "构建失败：build timed out" {
			t.Fatalf("timeout outcome: %+v", result)
		}
	case <-time.After(time.Second):
		t.Fatal("failure cleanup never completed")
	}
	if deployments.callCount() != 0 {
		t.Fatal("timed-out pipeline deployed")
	}
}
