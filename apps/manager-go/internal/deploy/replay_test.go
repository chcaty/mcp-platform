package deploy

import (
	"context"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/runtime"
)

func TestDeploymentManagerRollbackAndRetry(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{deployResult: runtime.DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)

	if _, err := manager.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy(v1) error = %v", err)
	}
	driver.deployResult = runtime.DeployResult{ContainerID: "container-2", InternalURL: "http://10.0.0.2:8000/mcp"}
	if _, err := manager.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: "v2"}); err != nil {
		t.Fatalf("Deploy(v2) error = %v", err)
	}
	stored, err := manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if stored.PreviousImage != "registry.local/weather:v1" {
		t.Fatalf("previousImage = %q", stored.PreviousImage)
	}

	rolled, err := manager.Rollback(ctx, "weather")
	if err != nil {
		t.Fatalf("Rollback() error = %v", err)
	}
	if rolled == nil || rolled.Image != "registry.local/weather:v1" || rolled.State != contracts.DeploymentHealthy {
		t.Fatalf("Rollback() = %#v", rolled)
	}
	if rolled.PreviousImage != "registry.local/weather:v2" {
		t.Errorf("previousImage after rollback = %q, want v2", rolled.PreviousImage)
	}

	// Retry on a healthy deployment is safe and resumes from the recorded image.
	retried, err := manager.Retry(ctx, "weather")
	if err != nil {
		t.Fatalf("Retry() error = %v", err)
	}
	if retried == nil || retried.Image != "registry.local/weather:v1" || retried.State != contracts.DeploymentHealthy {
		t.Fatalf("Retry() = %#v", retried)
	}
	recorded := driver.inputs()
	last := recorded[len(recorded)-1]
	if !last.Resume {
		t.Error("Retry() did not request resume semantics")
	}

	// Rollback with nothing to roll back to is a no-op that returns the record.
	driver.deployResult = runtime.DeployResult{ContainerID: "container-3", InternalURL: "http://10.0.0.2:8000/mcp"}
	if _, err := manager.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy(v1 again) error = %v", err)
	}
	if _, err := manager.Rollback(ctx, "weather"); err != nil {
		t.Fatalf("Rollback() on a fresh deployment error = %v", err)
	}
}
