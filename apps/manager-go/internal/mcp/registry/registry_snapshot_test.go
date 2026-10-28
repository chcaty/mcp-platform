package registry

import (
	"testing"

	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
)

func TestRegistrySnapshotsAreIndependentOfCallers(t *testing.T) {
	r := New(Options{})
	entry := &registryEntry{snapshot: mcpstate.ServerSnapshot{ID: "weather", Tools: []mcpclient.Tool{{
		Name: "forecast", InputSchema: map[string]any{"properties": map[string]any{"city": map[string]any{"type": "string"}}},
	}}}}
	r.store(entry)
	entry.snapshot.Tools[0].InputSchema["properties"].(map[string]any)["city"].(map[string]any)["type"] = "number"

	first, ok := r.Get("weather")
	if !ok {
		t.Fatal("stored route missing")
	}
	if got := first.Tools[0].InputSchema["properties"].(map[string]any)["city"].(map[string]any)["type"]; got != "string" {
		t.Fatalf("store retained the caller's nested map: %v", got)
	}
	first.Tools[0].InputSchema["properties"].(map[string]any)["city"].(map[string]any)["type"] = "boolean"
	listed := r.List()
	listed[0].Tools[0].InputSchema["properties"].(map[string]any)["city"].(map[string]any)["type"] = "integer"
	last, _ := r.Get("weather")
	if got := last.Tools[0].InputSchema["properties"].(map[string]any)["city"].(map[string]any)["type"]; got != "string" {
		t.Errorf("Get or List exposed the live nested map: %v", got)
	}
}
