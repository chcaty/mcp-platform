package pipeline

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestStopWaitsForTerminalPublicationWithoutCancelingItsContext(t *testing.T) {
	ctx := context.Background()
	builds := newFakePipelineBuilds()
	builds.autoCompleteTag = "built"
	entered, release := make(chan struct{}), make(chan struct{})
	contextError := make(chan error, 1)
	manager := NewManager(Options{Store: newPipelineTestStore(t), Builds: builds,
		Deployments: &fakePipelineDeployments{result: contracts.Deployment{ID: "d", State: contracts.DeploymentHealthy}},
		OnSettled: func(ctx context.Context, _ contracts.Pipeline, _ *contracts.Deployment) error {
			close(entered)
			<-release
			contextError <- ctx.Err()
			return ctx.Err()
		},
	})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }); manager.StopWork(); _ = manager.WaitWork(ctx) })
	if _, err := manager.Trigger(ctx, TriggerOptions{RepoID: "repo", McpID: "mcp"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("pipeline did not reach publication")
	}
	manager.StopWork()
	once.Do(func() { close(release) })
	select {
	case err := <-contextError:
		if err != nil {
			t.Fatalf("process stop interrupted terminal publication/audit: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("publication did not finish")
	}
	if err := manager.WaitWork(ctx); err != nil {
		t.Fatal(err)
	}
}
