package deploy

import (
	"context"
	"testing"

	"github.com/mcp-platform/manager/internal/runtime"
)

func TestDeploymentManagerFindByServerID(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{deployResult: runtime.DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)

	if _, err := manager.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy() error = %v", err)
	}
	owner, err := manager.FindByServerID(ctx, "weather")
	if err != nil {
		t.Fatalf("FindByServerID() error = %v", err)
	}
	if owner == nil || owner.ID != "weather" {
		t.Fatalf("FindByServerID(weather) = %#v", owner)
	}
	missing, err := manager.FindByServerID(ctx, "unknown")
	if err != nil {
		t.Fatalf("FindByServerID(unknown) error = %v", err)
	}
	if missing != nil {
		t.Fatalf("FindByServerID(unknown) = %#v, want nil", missing)
	}
}
