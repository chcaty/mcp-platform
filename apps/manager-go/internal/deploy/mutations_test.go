package deploy

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/runtime"
)

type deploymentEntityOnlyStore struct {
	*database.DocStore[Document]
}

func (s *deploymentEntityOnlyStore) Mutate(context.Context, func(*Document) error) (Document, error) {
	return Document{}, errors.New("hot deployment path used full-document Mutate")
}
func TestDeploymentLifecycleUsesEntityMutations(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "deployments.json")
	store := &deploymentEntityOnlyStore{database.NewFileDocStore(path, DefaultDocument, NormalizeDocument)}
	driver := &dmFakeDriver{deployResult: runtime.DeployResult{ContainerID: "container", InternalURL: "http://service/mcp"}}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver, func(options *Options) { options.Store = store })
	for _, tag := range []string{"v1", "v2"} {
		deployment, err := manager.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: tag})
		if err != nil || deployment.State != contracts.DeploymentHealthy {
			t.Fatalf("deploy=%+v %v", deployment, err)
		}
	}
	if _, err := manager.Rollback(ctx, "weather"); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Retry(ctx, "weather"); err != nil {
		t.Fatal(err)
	}
	if err := manager.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.failDeployment(ctx, "weather", errors.New("injected failure")); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Remove(ctx, "weather", false); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Forget(ctx, "weather", false); err != nil {
		t.Fatal(err)
	}
	if deployment, err := manager.Get(ctx, "weather"); err != nil || deployment != nil {
		t.Fatalf("forgotten=%+v %v", deployment, err)
	}
	fresh := database.NewFileDocStore(path, DefaultDocument, NormalizeDocument)
	loaded, err := fresh.Load(ctx)
	if err != nil || len(loaded.Deployments) != 0 {
		t.Fatalf("durable forget=%+v %v", loaded, err)
	}
}
