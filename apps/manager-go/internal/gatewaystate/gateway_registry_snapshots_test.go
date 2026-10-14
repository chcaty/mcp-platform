package gatewaystate

import (
	"encoding/json"
	"testing"

	"github.com/mcp-platform/manager/internal/mcpclient"
)

// The management API contract (contracts/openapi/manager/v1/schemas/mcp.yaml)
// declares tools, resources and prompts as required arrays, and the Console
// dereferences them directly (`selected.resources.find(...)`,
// `selected.prompts.length`, `selected.tools.filter(...)`). A nil slice must
// therefore never reach JSON: encoding/json renders it as null, the optional
// chaining in the Console only guards `selected`, and the resulting TypeError
// blanks the whole page because React has no error boundary.
//
// Regression guard for SafeSnapshot copying with append([]T(nil), ...), which
// returns nil when the source list is empty.
func TestSafeSnapshotKeepsEmptyCapabilityListsAsArrays(t *testing.T) {
	encoded, err := json.Marshal(SafeSnapshot(ServerSnapshot{ID: "empty", Status: ServerConnected}))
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
	safe := SafeSnapshot(snapshot)
	if len(safe.Tools) != 1 || safe.Tools[0].Name != "echo" {
		t.Fatalf("tools = %#v, want the single echo tool", safe.Tools)
	}
	safe.Tools[0].Name = "mutated"
	if snapshot.Tools[0].Name != "echo" {
		t.Error("SafeSnapshot aliased the caller's tools slice")
	}
}
