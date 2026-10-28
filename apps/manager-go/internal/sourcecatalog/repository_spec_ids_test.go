package sourcecatalog

import (
	"encoding/json"
	"testing"

	"github.com/mcp-platform/contracts"
)

// An enabled-but-empty MCP selection still serializes its MCPSelection, and the
// Console settings page reads `spec.mcpSelection?.mcpIds.length` — the optional
// chaining guards `mcpSelection`, not `mcpIds`, so a null list throws and blanks
// the page. IDs() must therefore never return nil.
//
// Regression guard for append([]string(nil), s.ids...), which returns nil when
// the selection is enabled but lists no ids.
func TestSelectedMCPIDsAreAlwaysAnArray(t *testing.T) {
	selection := selectedMCPs{enabled: true, ids: make([]string, 0), set: map[string]struct{}{}}
	if ids := selection.IDs(); ids == nil {
		t.Error("IDs() = nil for an enabled-but-empty selection, want a non-nil empty slice")
	}

	encoded, err := json.Marshal(contracts.MCPSelection{MCPIDs: selection.IDs()})
	if err != nil {
		t.Fatalf("marshal MCPSelection: %v", err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal MCPSelection: %v", err)
	}
	if got := string(decoded["mcpIds"]); got != "[]" {
		t.Errorf("mcpIds = %s, want [] (null blanks the Console settings page)", got)
	}
}
