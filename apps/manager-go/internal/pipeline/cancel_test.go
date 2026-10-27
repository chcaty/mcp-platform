package pipeline

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/lifecycle"
)

type cancelPipelineBuilds struct {
	*fakePipelineBuilds
	canceled  chan string
	cancelErr error
}

func (b *cancelPipelineBuilds) Cancel(ctx context.Context, id string) (*contracts.BuildJob, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b.cancelErr != nil {
		return nil, b.cancelErr
	}
	b.mu.Lock()
	job := b.jobs[id]
	if job == nil {
		b.mu.Unlock()
		return nil, nil
	}
	job.Phase = contracts.BuildCanceling
	copy := *job
	b.mu.Unlock()
	b.canceled <- id
	return &copy, nil
}

func TestPipelineCancelWaitsForOwnedBuildAndPreventsDeployment(t *testing.T) {
	ctx := context.Background()
	builds := &cancelPipelineBuilds{fakePipelineBuilds: newFakePipelineBuilds(), canceled: make(chan string, 2)}
	deployments := &fakePipelineDeployments{}
	var published atomic.Int32
	manager := NewManager(Options{Store: newPipelineTestStore(t), Builds: builds, Deployments: deployments, PollInterval: time.Millisecond,
		OnSettled: func(context.Context, contracts.Pipeline, *contracts.Deployment) error { published.Add(1); return nil },
	})
	p, err := manager.Trigger(ctx, TriggerOptions{RepoID: "repo", McpID: "mcp", Ref: "reviewed", PipIndexPreset: "official"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		builds.mu.Lock()
		for _, job := range builds.jobs {
			job.Phase = contracts.BuildCanceled
		}
		builds.mu.Unlock()
		waitForPipelineCondition(t, "pipeline worker to exit", manager.queue.Idle)
	}()
	select {
	case id := <-builds.triggeredCh:
		if id != p.BuildID || id == "" {
			t.Fatalf("child build was not durably linked before dispatch: %+v id=%s", p, id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("build did not start")
	}
	request, err := manager.Cancel(ctx, p.ID)
	if err != nil || request.Phase != contracts.PipelineCanceling {
		t.Fatalf("cancel: %+v %v", request, err)
	}
	select {
	case id := <-builds.canceled:
		if id != p.BuildID {
			t.Fatalf("canceled another build: %s", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("child build was not canceled")
	}
	if current, _ := manager.Get(ctx, p.ID); current.Phase != contracts.PipelineCanceling || current.FinishedAt != "" {
		t.Fatalf("pipeline finished before its build exited: %+v", current)
	}
	builds.mu.Lock()
	builds.jobs[p.BuildID].Phase = contracts.BuildCanceled
	builds.mu.Unlock()
	waitForPipelineCondition(t, "pipeline to finish cancellation", manager.queue.Idle)
	finished, err := manager.Get(ctx, p.ID)
	if err != nil || finished.Phase != contracts.PipelineCanceled || finished.FinishedAt == "" || finished.Error != "" {
		t.Fatalf("outcome: %+v %v", finished, err)
	}
	if deployments.callCount() != 0 || published.Load() != 0 {
		t.Fatal("canceled pipeline deployed or published")
	}
	if again, err := manager.Cancel(ctx, p.ID); err != nil || !reflect.DeepEqual(again, finished) {
		t.Fatalf("repeated cancellation changed state: %+v %v", again, err)
	}
}

func TestPipelineCancelBoundaryAndRecovery(t *testing.T) {
	ctx := context.Background()
	store := newPipelineTestStore(t)
	if _, err := store.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Mutate(ctx, func(d *PipelinesDocument) error {
		for _, phase := range []contracts.PipelinePhase{contracts.PipelineQueued, contracts.PipelineDeploying, contracts.PipelineDone, contracts.PipelineFailed, contracts.PipelineCanceling, contracts.PipelineCanceled} {
			d.Pipelines[string(phase)] = contracts.Pipeline{ID: string(phase), RepoID: "repo", McpID: "mcp", Phase: phase}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(Options{Store: store})
	for _, phase := range []contracts.PipelinePhase{contracts.PipelineDeploying, contracts.PipelineDone, contracts.PipelineFailed} {
		before, _ := manager.Get(ctx, string(phase))
		if _, err := manager.Cancel(ctx, before.ID); !errors.Is(err, lifecycle.ErrNotCancelable) {
			t.Fatalf("cancel %s: %v", phase, err)
		}
		after, _ := manager.Get(ctx, before.ID)
		if !reflect.DeepEqual(before, after) {
			t.Fatal("cancel changed a task past the boundary")
		}
	}
	queued, err := manager.Cancel(ctx, "queued")
	if err != nil || queued.Phase != contracts.PipelineCanceled || queued.FinishedAt == "" {
		t.Fatalf("queued cancel: %+v %v", queued, err)
	}
	if err := manager.PrepareRecovery(ctx); err != nil {
		t.Fatal(err)
	}
	waitForPipelineCondition(t, "recovered cancellation to settle", manager.queue.Idle)
	if p, _ := manager.Get(ctx, "canceling"); p.Phase != contracts.PipelineCanceled {
		t.Fatalf("cancel recovery lost intent: %+v", p)
	}
}

func TestPipelineCancelCanRetryChildCleanupFailure(t *testing.T) {
	ctx := context.Background()
	builds := &cancelPipelineBuilds{fakePipelineBuilds: newFakePipelineBuilds(), canceled: make(chan string, 1), cancelErr: errors.New("build store unavailable")}
	store := newPipelineTestStore(t)
	if _, err := store.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Mutate(ctx, func(d *PipelinesDocument) error {
		d.Pipelines["p"] = contracts.Pipeline{ID: "p", RepoID: "repo", McpID: "mcp", BuildID: "child", Phase: contracts.PipelineCanceling}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(Options{Store: store, Builds: builds, PollInterval: time.Millisecond})
	builds.jobs["child"] = &contracts.BuildJob{ID: "child", RepoID: "repo", McpID: "mcp", Phase: contracts.BuildBuilding}
	if _, err := manager.Cancel(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	waitForPipelineCondition(t, "failed cleanup to exit", manager.queue.Idle)
	p, _ := manager.Get(ctx, "p")
	if p.Phase != contracts.PipelineCanceling || p.Error == "" || p.FinishedAt != "" {
		t.Fatalf("cleanup failure falsely completed: %+v", p)
	}
	builds.cancelErr = nil
	builds.mu.Lock()
	builds.jobs["child"].Phase = contracts.BuildCanceled
	builds.mu.Unlock()
	if _, err := manager.Cancel(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	waitForPipelineCondition(t, "cleanup retry to exit", manager.queue.Idle)
	if p, _ := manager.Get(ctx, "p"); p.Phase != contracts.PipelineCanceled || p.Error != "" {
		t.Fatalf("cleanup could not be retried: %+v", p)
	}
}
