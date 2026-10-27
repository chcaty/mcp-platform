package pipeline

import (
	"context"
	"errors"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

type entityPipelineStore struct {
	*database.DocStore[PipelinesDocument]
}

func (*entityPipelineStore) Get() PipelinesDocument { panic("hot pipeline read copied all history") }
func (*entityPipelineStore) Mutate(context.Context, func(*PipelinesDocument) error) (PipelinesDocument, error) {
	return PipelinesDocument{}, errors.New("hot pipeline write copied all history")
}

func TestPipelineHotPathsUseEntityReadsAndWrites(t *testing.T) {
	ctx := context.Background()
	store := &entityPipelineStore{database.NewFileDocStore("", CreateDefaultPipelines, NormalizePipelinesDocument)}
	builds := newFakePipelineBuilds()
	builds.autoCompleteTag = "built"
	manager := NewManager(Options{Store: store, Builds: builds, Deployments: &fakePipelineDeployments{result: contracts.Deployment{ID: "d", State: contracts.DeploymentHealthy}}})
	t.Cleanup(func() { manager.StopWork(); _ = manager.WaitWork(ctx) })
	p, err := manager.Trigger(ctx, TriggerOptions{RepoID: "repo", McpID: "mcp"})
	if err != nil {
		t.Fatal(err)
	}
	waitForPipelineCondition(t, "entity pipeline to finish", func() bool { current, err := manager.Get(ctx, p.ID); return err == nil && current.Phase == "done" })
}
