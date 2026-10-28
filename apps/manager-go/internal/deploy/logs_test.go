package deploy

import (
	"context"
	"testing"

	"github.com/mcp-platform/manager/internal/runtime"
)

func TestDeploymentManagerOperationLog(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{deployResult: runtime.DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
	if _, err := manager.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy() error = %v", err)
	}

	lines, err := manager.ReadLog(ctx, "weather", 0)
	if err != nil {
		t.Fatalf("ReadLog() error = %v", err)
	}
	if len(lines) != 2 {
		t.Fatalf("ReadLog() = %#v, want 2 lines", lines)
	}
	if lines[0] != "[deploy] start registry.local/weather:v1" {
		t.Errorf("first log line = %q", lines[0])
	}
	if lines[1] != "[deploy] healthy at http://10.0.0.2:8000/mcp" {
		t.Errorf("second log line = %q", lines[1])
	}

	slice, err := manager.ReadLogSlice(ctx, "weather", 1, 1)
	if err != nil {
		t.Fatalf("ReadLogSlice() error = %v", err)
	}
	if slice.Total != 2 {
		t.Errorf("total = %d, want 2", slice.Total)
	}
	if len(slice.Lines) != 1 || slice.Lines[0] != "[deploy] healthy at http://10.0.0.2:8000/mcp" {
		t.Errorf("slice = %#v", slice.Lines)
	}

	// A deployment that never logged reads as an empty result, not an error.
	missing, err := manager.ReadLog(ctx, "unknown", 0)
	if err != nil {
		t.Fatalf("ReadLog(unknown) error = %v", err)
	}
	if len(missing) != 0 {
		t.Errorf("ReadLog(unknown) = %#v, want empty", missing)
	}
}
