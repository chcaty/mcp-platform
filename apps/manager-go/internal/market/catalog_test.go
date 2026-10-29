package market

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestBuildKeepsSourceIdentityAndInstalledRevision(t *testing.T) {
	info := &contracts.MCPMetadata{Description: "Review invoices", Categories: []string{"Finance"}}
	inputs := []Source{
		{ID: "invoice", Owner: "repo-a", DisplayName: "Invoice", Metadata: info, Origin: contracts.MarketOrigin{Type: "repository", RepoID: "repo-a", McpID: "invoice", Commit: "head"}, ServiceIDs: []string{"read", "write"}},
		{ID: "invoice", Owner: "repo-a", Origin: contracts.MarketOrigin{Type: "deployment", RepoID: "repo-a", McpID: "invoice", DeploymentID: "blue"}, Instance: &contracts.MarketInstance{ID: "blue", State: contracts.DeploymentHealthy, Commit: "old", ImageDigest: "sha256:old", ServiceIDs: []string{"blue"}}, ServiceIDs: []string{"blue"}, ConfirmedServiceIDs: []string{"blue"}, State: "starting"},
		{ID: "invoice", Owner: "repo-a", Origin: contracts.MarketOrigin{Type: "deployment", RepoID: "repo-a", McpID: "invoice", DeploymentID: "green"}, Instance: &contracts.MarketInstance{ID: "green", State: contracts.DeploymentStopped, Commit: "older", ServiceIDs: []string{"green"}}, ServiceIDs: []string{"green"}, State: "stopped"},
		{ID: "invoice", Owner: "repo-b", Origin: contracts.MarketOrigin{Type: "repository", RepoID: "repo-b", McpID: "invoice"}},
		{ID: "invoice", Owner: "/private/development/invoice", Origin: contracts.MarketOrigin{Type: "local", McpID: "invoice"}},
		{ID: "invoice", Owner: "invoice", Origin: contracts.MarketOrigin{Type: "external", McpID: "invoice"}},
	}
	observations := []contracts.McpServiceCatalogEntry{{ID: "blue", ObservedState: contracts.ObservedConnected, Capabilities: &contracts.McpCapabilitySnapshot{Tools: []any{"query", "save"}}}}
	entries := Build(inputs, observations)
	if len(entries) != 4 {
		t.Fatalf("got %d entries, want four independent sources", len(entries))
	}
	entry := findEntry(t, entries, Key("repository", "repo-a", "invoice"))
	if entry.DeploymentCount != 2 || len(entry.Instances) != 2 || len(entry.Origins) != 3 {
		t.Fatalf("lost source/instances: %+v", entry)
	}
	if entry.DisplayName != "Invoice" || entry.Metadata.Description != "Review invoices" {
		t.Fatalf("lost repository metadata: %+v", entry)
	}
	if entry.Origins[0].Commit != "head" || entry.Instances[0].Commit != "old" {
		t.Fatalf("source and installed revisions mixed: %+v", entry)
	}
	if !entry.Capabilities.Known || entry.Capabilities.Tools != 2 || entry.ObservedState != "connected" {
		t.Fatalf("invalid runtime summary: %+v", entry)
	}
	for _, item := range entries {
		if len(item.Conflicts) == 0 {
			t.Fatalf("same MCP ID across sources must be explicit: %+v", item)
		}
	}
	encoded, _ := json.Marshal(entries)
	if strings.Contains(string(encoded), "/private/") {
		t.Fatal("local source path leaked")
	}
	info.Description = "changed"
	if entry.Metadata.Description != "Review invoices" {
		t.Fatal("read model aliases source metadata")
	}
}

func TestBuildGroupsEndpointsAndAvoidsAmbiguousObservations(t *testing.T) {
	inputs := []Source{
		{ID: "suite", Owner: "repo", Origin: contracts.MarketOrigin{Type: "repository", RepoID: "repo", McpID: "suite"}, ServiceIDs: []string{"reader", "writer"}, ConfirmedServiceIDs: []string{"writer"}},
		{ID: "other", Owner: "external", Origin: contracts.MarketOrigin{Type: "external", McpID: "other"}, ServiceIDs: []string{"reader"}},
	}
	entries := Build(inputs, []contracts.McpServiceCatalogEntry{
		{ID: "reader", ObservedState: contracts.ObservedConnected, Capabilities: &contracts.McpCapabilitySnapshot{Tools: []any{"private-tool"}}},
		{ID: "writer", ObservedState: contracts.ObservedConnected, Capabilities: &contracts.McpCapabilitySnapshot{Tools: []any{"save"}}},
	})
	entry := findEntry(t, entries, Key("repository", "repo", "suite"))
	if len(entries) != 2 || len(entry.ServiceIDs) != 1 || entry.ServiceIDs[0] != "writer" || entry.Capabilities.Tools != 1 || len(entry.Conflicts) == 0 {
		t.Fatalf("wrong endpoint aggregation: %+v", entries)
	}
	other := findEntry(t, entries, Key("external", "external", "other"))
	if other.Capabilities.Known || other.ObservedState == "connected" {
		t.Fatalf("ambiguous route attributed to external source: %+v", other)
	}
}

func TestBuildUsesConfirmedOwnerForCollidingRoute(t *testing.T) {
	entries := Build([]Source{
		{ID: "same", Owner: "repo", Origin: contracts.MarketOrigin{Type: "repository", RepoID: "repo", McpID: "same"}, ServiceIDs: []string{"same"}},
		{ID: "same", Owner: "same", Origin: contracts.MarketOrigin{Type: "external", McpID: "same"}, ServiceIDs: []string{"same"}, ConfirmedServiceIDs: []string{"same"}},
	}, []contracts.McpServiceCatalogEntry{{ID: "same", ObservedState: contracts.ObservedConnected, Capabilities: &contracts.McpCapabilitySnapshot{Tools: []any{"query"}}}})
	external := findEntry(t, entries, Key("external", "same", "same"))
	repository := findEntry(t, entries, Key("repository", "repo", "same"))
	if len(external.ServiceIDs) != 1 || !external.Capabilities.Known || external.ObservedState != "connected" {
		t.Fatalf("confirmed owner lost: %+v", external)
	}
	if len(repository.ServiceIDs) != 0 || repository.Capabilities.Known || repository.ObservedState == "connected" {
		t.Fatalf("other source got runtime observation: %+v", repository)
	}
}

func TestBuildDropsUnsafePersistedMetadata(t *testing.T) {
	entries := Build([]Source{{ID: "legacy", Owner: "legacy", Origin: contracts.MarketOrigin{Type: "external"}, Metadata: &contracts.MCPMetadata{DocumentationURL: "javascript:alert(1)"}}}, nil)
	if len(entries) != 1 || entries[0].Metadata != nil {
		t.Fatalf("invalid persisted metadata escaped validation: %+v", entries)
	}
}

func TestBuildDoesNotAttachUnconfirmedLiveRouteByNameAlone(t *testing.T) {
	entries := Build([]Source{{ID: "same", Owner: "repo", Origin: contracts.MarketOrigin{Type: "repository", RepoID: "repo", McpID: "same"}, ServiceIDs: []string{"same"}}}, []contracts.McpServiceCatalogEntry{{ID: "same", ObservedState: contracts.ObservedConnected, Capabilities: &contracts.McpCapabilitySnapshot{Tools: []any{"different-source"}}}})
	if len(entries) != 1 || len(entries[0].ServiceIDs) != 0 || entries[0].Capabilities.Known || entries[0].ObservedState == "connected" {
		t.Fatalf("attributed a runtime without identity evidence: %+v", entries)
	}
}

func TestBuildDeduplicatesLegacyDescriptorsByCapabilityIdentity(t *testing.T) {
	entries := Build(nil, []contracts.McpServiceCatalogEntry{{ID: "known", ObservedState: contracts.ObservedConnected, Capabilities: &contracts.McpCapabilitySnapshot{
		Tools:     []any{"query", map[string]any{"name": "query", "description": "new version"}},
		Resources: []any{"ui://app", map[string]any{"uri": "ui://app", "description": "updated"}},
		Prompts:   []any{"review", map[string]any{"name": "review", "description": "updated"}},
	}}})
	if caps := entries[0].Capabilities; caps.Tools != 1 || caps.Resources != 1 || caps.Prompts != 1 {
		t.Fatalf("counted descriptor revisions instead of capabilities: %+v", caps)
	}
}

func TestBuildEmptyUsesJSONArrayCollections(t *testing.T) {
	entries := Build(nil, nil)
	encoded, _ := json.Marshal(entries)
	if string(encoded) != "[]" {
		t.Fatalf("empty directory: %s", encoded)
	}
}

func findEntry(t *testing.T, entries []contracts.MarketEntry, id string) contracts.MarketEntry {
	t.Helper()
	for _, entry := range entries {
		if entry.ID == id {
			return entry
		}
	}
	t.Fatalf("entry %s not found", id)
	return contracts.MarketEntry{}
}
