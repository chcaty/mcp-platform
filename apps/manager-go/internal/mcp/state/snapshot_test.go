package state

import (
	"encoding/json"
	"testing"

	"github.com/mcp-platform/contracts"
	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
)

// The management API contract (contracts/openapi/manager/v1/schemas/mcp.yaml)
// declares tools, resources and prompts as required arrays, and the Console
// dereferences them directly (`selected.resources.find(...)`,
// `selected.prompts.length`, `selected.tools.filter(...)`). A nil slice must
// therefore never reach JSON: encoding/json renders it as null, the optional
// chaining in the Console only guards `selected`, and the resulting TypeError
// blanks the whole page because React has no error boundary.
//
// Regression guard for RedactSnapshot copying with append([]T(nil), ...), which
// returns nil when the source list is empty.
func TestSafeSnapshotKeepsEmptyCapabilityListsAsArrays(t *testing.T) {
	encoded, err := json.Marshal(RedactSnapshot(ServerSnapshot{ID: "empty", Status: ServerConnected}))
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	for _, field := range []string{"tools", "resources", "prompts"} {
		raw, ok := decoded[field]
		if !ok {
			t.Fatalf("%s missing from the snapshot JSON: %s", field, encoded)
		}
		if string(raw) != "[]" {
			t.Errorf("%s = %s, want [] (null breaks the Console render)", field, raw)
		}
	}
}

// Redaction must still hand back a copy: the API layer mutates what it returns
// and must not reach back into the registry's live snapshot.
func TestSafeSnapshotCopiesCapabilityLists(t *testing.T) {
	snapshot := ServerSnapshot{
		ID:     "copied",
		Status: ServerConnected,
		Tools:  []mcpclient.Tool{{Name: "echo"}},
	}
	safe := RedactSnapshot(snapshot)
	if len(safe.Tools) != 1 || safe.Tools[0].Name != "echo" {
		t.Fatalf("tools = %#v, want the single echo tool", safe.Tools)
	}
	safe.Tools[0].Name = "mutated"
	if snapshot.Tools[0].Name != "echo" {
		t.Error("SafeSnapshot aliased the caller's tools slice")
	}
}

func TestSnapshotMetadataDoesNotAliasStoredConfiguration(t *testing.T) {
	snapshot := ServerSnapshot{Config: contracts.McpServerConfig{Metadata: &contracts.MCPMetadata{
		Description: "Forecast", Categories: []string{"Utilities"}, Tags: []string{"weather"},
	}}}
	clone := CloneSnapshot(snapshot)
	clone.Config.Metadata.Description = "Changed"
	clone.Config.Metadata.Categories[0] = "Changed"
	clone.Config.Metadata.Tags[0] = "Changed"
	if metadata := snapshot.Config.Metadata; metadata.Description != "Forecast" || metadata.Categories[0] != "Utilities" || metadata.Tags[0] != "weather" {
		t.Fatal("snapshot metadata aliases stored configuration")
	}
}

func TestSafeSnapshotDoesNotShareNestedCapabilityData(t *testing.T) {
	snapshot := ServerSnapshot{
		Config: contracts.McpServerConfig{Transport: "http", Headers: map[string]string{"Authorization": "secret"}},
		Tools: []mcpclient.Tool{{Name: "echo", InputSchema: map[string]any{
			"properties": map[string]any{"value": map[string]any{"type": "string"}},
		}}},
		Resources:         []mcpclient.Resource{{Meta: map[string]any{"ui": map[string]any{"theme": "light"}}}},
		ResourceTemplates: []mcpclient.ResourceTemplate{{Icons: []map[string]any{{"src": "original"}}}},
		Prompts:           []mcpclient.Prompt{{Arguments: []mcpclient.PromptArgument{{Name: "original"}}}},
		Protocol: &contracts.McpProtocolDiagnostics{Capabilities: map[string]any{
			"tools": map[string]any{"listChanged": true},
		}},
	}
	safe := RedactSnapshot(snapshot)
	safe.Tools[0].InputSchema["properties"].(map[string]any)["value"].(map[string]any)["type"] = "number"
	safe.Resources[0].Meta["ui"].(map[string]any)["theme"] = "dark"
	safe.ResourceTemplates[0].Icons[0]["src"] = "changed"
	safe.Prompts[0].Arguments[0].Name = "changed"
	safe.Protocol.Capabilities["tools"].(map[string]any)["listChanged"] = false
	safe.Config.Headers["Authorization"] = "changed"
	if got := snapshot.Tools[0].InputSchema["properties"].(map[string]any)["value"].(map[string]any)["type"]; got != "string" {
		t.Errorf("original tool schema changed: %v", got)
	}
	if got := snapshot.Resources[0].Meta["ui"].(map[string]any)["theme"]; got != "light" {
		t.Errorf("original resource metadata changed: %v", got)
	}
	if got := snapshot.ResourceTemplates[0].Icons[0]["src"]; got != "original" {
		t.Errorf("original icon changed: %v", got)
	}
	if got := snapshot.Prompts[0].Arguments[0].Name; got != "original" {
		t.Errorf("original prompt argument changed: %v", got)
	}
	if got := snapshot.Protocol.Capabilities["tools"].(map[string]any)["listChanged"]; got != true {
		t.Errorf("original protocol capabilities changed: %v", got)
	}
	if got := snapshot.Config.Headers["Authorization"]; got != "secret" {
		t.Errorf("original config headers changed: %v", got)
	}
}
