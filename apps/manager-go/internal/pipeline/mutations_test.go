package pipeline

import (
	"context"
	"errors"
	"testing"

	"github.com/mcp-platform/contracts"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

type entityPipelineStore struct {
	*docstore.Store[Document]
}

func (*entityPipelineStore) Get() Document { panic("hot pipeline read copied all history") }
func (*entityPipelineStore) Mutate(context.Context, func(*Document) error) (Document, error) {
	return Document{}, errors.New("hot pipeline write copied all history")
}

func TestPipelineHotPathsUseEntityReadsAndWrites(t *testing.T) {
	ctx := context.Background()
	store := &entityPipelineStore{docstore.NewFile("", DefaultDocument, NormalizeDocument)}
	builds := newFakePipelineBuilds()
	builds.autoCompleteTag = "built"
	manager := New(Options{Store: store, Builds: builds, Deployments: &fakePipelineDeployments{result: contracts.Deployment{ID: "d", State: contracts.DeploymentHealthy}}})
	t.Cleanup(func() { manager.StopWork(); _ = manager.WaitWork(ctx) })
	p, err := manager.Trigger(ctx, TriggerOptions{RepoID: "repo", McpID: "mcp"})
	if err != nil {
		t.Fatal(err)
	}
	waitForPipelineCondition(t, "entity pipeline to finish", func() bool { current, err := manager.Get(ctx, p.ID); return err == nil && current.Phase == "done" })
}
