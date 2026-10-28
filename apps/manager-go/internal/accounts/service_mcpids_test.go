package accounts

import (
	"context"
	"encoding/json"
	"testing"
)

// The management API contract types mcpIds as a required array and the Console
// dereferences it directly (`account.mcpIds.join(", ")` when the account form
// opens), so an account with no MCP grants has to marshal as [] rather than
// null. Regression guard for append([]string(nil), ids...), which returns nil
// when ids is empty and therefore rendered the Console account page blank.
func TestListedAccountsKeepMCPIDsAsAnArray(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()
	if _, err := service.Setup(ctx, CreateInput{Username: "admin.user", Password: "password-1"}); err != nil {
		t.Fatalf("Setup: %v", err)
	}

	// List always reads back through the repository, which is where the copy
	// that used to lose the empty-but-non-nil slice lives.
	items, err := service.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("List returned %d accounts, want 1", len(items))
	}

	encoded, err := json.Marshal(items[0])
	if err != nil {
		t.Fatalf("marshal account: %v", err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal account: %v", err)
	}
	if got := string(decoded["mcpIds"]); got != "[]" {
		t.Errorf("mcpIds = %s, want [] (null blanks the Console account page)", got)
	}
}

func TestCopyIDsAlwaysReturnsNonNil(t *testing.T) {
	for name, input := range map[string][]string{"nil": nil, "empty": {}} {
		out := copyIDs(input)
		if out == nil {
			t.Errorf("copyIDs(%s) = nil, want a non-nil empty slice", name)
		}
		if len(out) != 0 {
			t.Errorf("copyIDs(%s) = %#v, want empty", name, out)
		}
	}
	// The copy must stay a copy.
	source := []string{"echo-test"}
	out := copyIDs(source)
	out[0] = "mutated"
	if source[0] != "echo-test" {
		t.Error("copyIDs aliased its input")
	}
}
