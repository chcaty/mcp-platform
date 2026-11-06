package pipeline

import (
	"context"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestRecoveryClosesOwnedChildrenBeforeRequeueing(t *testing.T) {
	ctx := context.Background()
	for _, phase := range []contracts.PipelinePhase{contracts.PipelineBuilding, contracts.PipelineFailed, contracts.PipelineCanceled, contracts.PipelineCanceling} {
		t.Run(string(phase), func(t *testing.T) {
			store := newPipelineTestStore(t)
			if _, err := store.Load(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Mutate(ctx, func(d *Document) error {
				d.Pipelines["p"] = Record{Pipeline: contracts.Pipeline{ID: "p", RepoID: "repo", McpID: "mcp", BuildID: "child", Phase: phase}}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			builds := newFakePipelineBuilds()
			builds.jobs["child"] = &contracts.BuildJob{ID: "child", RepoID: "repo", McpID: "mcp", Phase: contracts.BuildQueued}
			manager := New(Options{Store: store, Builds: builds})
			manager.PauseWork()
			t.Cleanup(func() { manager.StopWork(); _ = manager.WaitWork(ctx) })
			if err := manager.PrepareRecovery(ctx); err != nil {
				t.Fatal(err)
			}
			job, err := builds.Job(ctx, "child")
			if err != nil || job.Phase != contracts.BuildCanceled {
				t.Fatalf("orphan child was left runnable: %+v %v", job, err)
			}
		})
	}
}

func TestRecoveryRetainsCompletedArtifactAtBuildDeployBoundary(t *testing.T) {
	ctx := context.Background()
	store := newPipelineTestStore(t)
	if _, err := store.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Mutate(ctx, func(d *Document) error {
		d.Pipelines["p"] = Record{Pipeline: contracts.Pipeline{ID: "p", RepoID: "repo", McpID: "mcp", BuildID: "child", Ref: "commit", Phase: contracts.PipelineBuilding}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	builds := newFakePipelineBuilds()
	builds.jobs["child"] = &contracts.BuildJob{
		ID: "child", RepoID: "repo", McpID: "mcp", Ref: "commit", Commit: "commit", Phase: contracts.BuildDone,
		Tag: "built", Digest: "sha256:" + strings.Repeat("a", 64), ImageRepository: "registry.test/mcp",
		Manifest: &contracts.CatalogMcp{RepoID: "repo", ID: "mcp", Commit: "commit", ImageRepository: "registry.test/mcp"},
	}
	manager := New(Options{Store: store, Builds: builds, Deployments: &fakePipelineDeployments{result: contracts.Deployment{ID: "d", State: contracts.DeploymentHealthy}}})
	t.Cleanup(func() { manager.StopWork(); _ = manager.WaitWork(ctx) })
	if err := manager.PrepareRecovery(ctx); err != nil {
		t.Fatal(err)
	}
	p, _ := manager.Get(ctx, "p")
	if p.Phase != contracts.PipelineFailed || p.Tag != "built" || p.BuildID != "child" {
		t.Fatalf("recovery lost a completed artifact: %+v", p)
	}
	retry, err := manager.Retry(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	waitForPipelineCondition(t, "retry to deploy recorded artifact", func() bool { p, _ := manager.Get(ctx, retry.ID); return p.Phase == contracts.PipelineDone })
	if len(builds.triggeredIDs()) != 0 {
		t.Fatal("recovery retry rebuilt an already pushed image")
	}
}

func TestCancellationDoesNotTouchForeignChild(t *testing.T) {
	ctx := context.Background()
	store := newPipelineTestStore(t)
	if _, err := store.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Mutate(ctx, func(d *Document) error {
		d.Pipelines["p"] = Record{Pipeline: contracts.Pipeline{ID: "p", RepoID: "repo", McpID: "mcp", BuildID: "foreign", Phase: contracts.PipelineBuilding}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	builds := newFakePipelineBuilds()
	builds.jobs["foreign"] = &contracts.BuildJob{ID: "foreign", RepoID: "other", McpID: "other", Phase: contracts.BuildQueued}
	manager := New(Options{Store: store, Builds: builds})
	t.Cleanup(func() { manager.StopWork(); _ = manager.WaitWork(ctx) })
	if _, err := manager.Cancel(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	waitForPipelineCondition(t, "rejected child cleanup to exit", manager.queue.Idle)
	job, _ := builds.Job(ctx, "foreign")
	p, _ := manager.Get(ctx, "p")
	if job.Phase != contracts.BuildQueued || p.Phase != contracts.PipelineCanceling || p.Error == "" {
		t.Fatalf("foreign child cancellation: child=%+v parent=%+v", job, p)
	}
}
