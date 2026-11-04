package market

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestBuildProjectsExistingServicesWithoutOfflineCapabilities(t *testing.T) {
	entries := Build([]Source{{
		ID: "suite", Owner: "repo", Origin: contracts.MarketOrigin{Type: "repository", RepoID: "repo"},
		ServiceIDs: []string{"offline", "live"}, ConfirmedServiceIDs: []string{"offline", "live"},
	}}, []contracts.McpServiceCatalogEntry{
		{ID: "offline", ObservedState: contracts.ObservedError, Capabilities: &contracts.McpCapabilitySnapshot{Tools: []any{"stale-tool"}}},
		{ID: "live", ObservedState: contracts.ObservedConnected, Capabilities: &contracts.McpCapabilitySnapshot{Tools: []any{
			map[string]any{"name": "open_form", "_meta": map[string]any{"ui": map[string]any{"resourceUri": "ui://form"}, "private": "private-metadata"}},
			map[string]any{"name": "save", "_meta": map[string]any{"ui": map[string]any{"visibility": []any{"app"}}}},
			"query",
		}}},
	})
	entry := entries[0]
	if len(entry.Services) != 2 || entry.Services[0].ID != "live" || entry.Services[1].ID != "offline" {
		t.Fatalf("existing services = %+v", entry.Services)
	}
	if entry.Services[1].Capabilities.Known || entry.Services[1].Capabilities.Tools != 0 {
		t.Fatalf("offline capabilities exposed: %+v", entry.Services[1])
	}
	want := contracts.MarketCapabilities{Known: true, Tools: 3, Apps: 1, PlaygroundTools: 1}
	if entry.Capabilities != want || entry.Services[0].Capabilities != want {
		t.Fatalf("aggregate=%+v service=%+v, want %+v", entry.Capabilities, entry.Services[0].Capabilities, want)
	}
	encoded, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "private-metadata") || strings.Contains(string(encoded), "ui://form") || strings.Contains(string(encoded), "stale-tool") {
		t.Fatalf("capability descriptors escaped the directory: %s", encoded)
	}
}

func TestBuildClassifiesToolsLikeTheExistingWorkbench(t *testing.T) {
	for _, test := range []struct {
		name        string
		meta        map[string]any
		apps, tools int
	}{
		{name: "ordinary", tools: 1},
		{name: "nested App", meta: map[string]any{"ui": map[string]any{"resourceUri": "ui://form"}}, apps: 1},
		{name: "legacy App", meta: map[string]any{"ui/resourceUri": "ui://form"}, apps: 1},
		{name: "ChatGPT fallback", meta: map[string]any{"openai/outputTemplate": "ui://form"}, apps: 1},
		{name: "invalid nested URI does not fall back", meta: map[string]any{"ui": map[string]any{"resourceUri": "https://invalid"}, "ui/resourceUri": "ui://form", "openai/outputTemplate": "ui://fallback"}, tools: 1},
		{name: "wrong UI type keeps legacy fallback", meta: map[string]any{"ui": "invalid", "ui/resourceUri": "ui://form"}, apps: 1},
		{name: "array UI keeps legacy fallback", meta: map[string]any{"ui": []any{}, "ui/resourceUri": "ui://form"}, apps: 1},
		{name: "null nested URI does not fall back", meta: map[string]any{"ui": map[string]any{"resourceUri": nil}, "ui/resourceUri": "ui://form"}, tools: 1},
		{name: "non-string nested URI", meta: map[string]any{"ui": map[string]any{"resourceUri": true}}, tools: 1},
		{name: "empty nested URI does not fall back", meta: map[string]any{"ui": map[string]any{"resourceUri": ""}, "openai/outputTemplate": "ui://form"}, tools: 1},
		{name: "invalid legacy URI does not fall back", meta: map[string]any{"ui/resourceUri": "https://invalid", "openai/outputTemplate": "ui://form"}, tools: 1},
		{name: "app only", meta: map[string]any{"ui": map[string]any{"visibility": []any{"app"}}}},
		{name: "mixed visibility", meta: map[string]any{"ui": map[string]any{"visibility": []any{"model", "app"}}}, tools: 1},
		{name: "legacy private", meta: map[string]any{"openai/visibility": "private"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			entries := Build(nil, []contracts.McpServiceCatalogEntry{{ID: "live", ObservedState: contracts.ObservedConnected,
				Capabilities: &contracts.McpCapabilitySnapshot{Tools: []any{map[string]any{"name": "test", "_meta": test.meta}}},
			}})
			caps := entries[0].Capabilities
			if caps.Tools != 1 || caps.Apps != test.apps || caps.PlaygroundTools != test.tools {
				t.Fatalf("capabilities=%+v, want tools=1 apps=%d playgroundTools=%d", caps, test.apps, test.tools)
			}
		})
	}
}

func TestBuildUnionsToolKindsAcrossRoutes(t *testing.T) {
	source := Source{ID: "suite", Owner: "repo", Origin: contracts.MarketOrigin{Type: "repository", RepoID: "repo"},
		ServiceIDs: []string{"plain", "app", "private"}, ConfirmedServiceIDs: []string{"plain", "app", "private"}}
	observations := []contracts.McpServiceCatalogEntry{
		{ID: "plain", ObservedState: contracts.ObservedConnected, Capabilities: &contracts.McpCapabilitySnapshot{Tools: []any{"same"}}},
		{ID: "app", ObservedState: contracts.ObservedConnected, Capabilities: &contracts.McpCapabilitySnapshot{Tools: []any{
			map[string]any{"name": "same", "_meta": map[string]any{"ui": map[string]any{"resourceUri": "ui://form"}}},
		}}},
		{ID: "private", ObservedState: contracts.ObservedConnected, Capabilities: &contracts.McpCapabilitySnapshot{Tools: []any{
			map[string]any{"name": "same", "_meta": map[string]any{"ui": map[string]any{"visibility": []any{"app"}}}},
		}}},
	}
	for _, ordered := range [][]contracts.McpServiceCatalogEntry{observations, {observations[2], observations[1], observations[0]}} {
		entry := Build([]Source{source}, ordered)[0]
		want := contracts.MarketCapabilities{Known: true, Tools: 1, Apps: 1, PlaygroundTools: 1}
		if entry.Capabilities != want {
			t.Fatalf("cross-route capabilities = %+v, want %+v", entry.Capabilities, want)
		}
	}
}
