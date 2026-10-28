package deploy

import (
	"context"
	"testing"

	"github.com/mcp-platform/manager/internal/runtime"
)

// TestDeploySyncsTheRepositoryFirst pins the missing sync: deploy() logged
// nothing and read the last scan's entry, so it could deploy a stale commit or
// report "MCP not found" for a repository that had simply never been cloned.
func TestDeploySyncsTheRepositoryFirst(t *testing.T) {
	ctx := context.Background()
	catalog := dmSingleEndpointCatalog()
	driver := &dmFakeDriver{kind: "docker", deployResult: runtime.DeployResult{ContainerID: "c1", InternalURL: "http://10.0.0.2:8001/mcp"}}
	manager := newDMTestManager(t, catalog, driver)

	if _, err := manager.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: "t1"}); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if len(catalog.synced) != 1 || catalog.synced[0] != "repo" {
		t.Fatalf("synced = %v, want the deployed repository", catalog.synced)
	}
}

func TestDirectDeployRejectsStaleCatalogAfterSyncFailure(t *testing.T) {
	catalog := dmSingleEndpointCatalog()
	catalog.checkoutError = "Git is offline"
	driver := &dmFakeDriver{}
	manager := newDMTestManager(t, catalog, driver)
	if _, err := manager.Deploy(context.Background(), Request{RepoID: "repo", McpID: "weather", Tag: "old"}); err == nil {
		t.Fatal("direct deployment used the last good manifest after sync failed")
	}
	if deploys, _ := driver.calls(); deploys != 0 {
		t.Fatalf("driver was called %d times", deploys)
	}
}
