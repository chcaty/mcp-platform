package mcptasks

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

func TestCapabilityAndSubscriptionHelpersPreserveCallerData(t *testing.T) {
	params := map[string]any{"_meta": map[string]any{
		"vendor/trace": "trace", ClientCapabilitiesMetaKey: map[string]any{
			"sampling": map[string]any{}, "extensions": map[string]any{"vendor/other": map[string]any{}},
		},
	}}
	prepared := WithCapability(params)
	if HasClientCapability(params) || !HasClientCapability(prepared) {
		t.Fatal("capability merge mutated input or did not opt in")
	}
	meta := prepared["_meta"].(map[string]any)
	capabilities := meta[ClientCapabilitiesMetaKey].(map[string]any)
	if meta["vendor/trace"] != "trace" || capabilities["sampling"] == nil || capabilities["extensions"].(map[string]any)["vendor/other"] == nil {
		t.Fatal("capabilities were lost", prepared)
	}
	filter := map[string]any{"notifications": map[string]any{"toolsListChanged": true}}
	contributed := ContributeTaskFilter(filter, []string{"two", "one", "two"})
	if !reflect.DeepEqual(ReadAcceptedTaskIDs(contributed), []string{"two", "one"}) || len(ReadAcceptedTaskIDs(filter)) != 0 {
		t.Fatal("task filter merge", contributed, filter)
	}
	if contributed["notifications"].(map[string]any)["toolsListChanged"] != true {
		t.Fatal("other subscriptions lost")
	}
	if ids := ReadAcceptedTaskIDs(map[string]any{"notifications": map[string]any{"taskIds": []any{"one", nil}}}); len(ids) != 0 {
		t.Fatal("malformed task IDs accepted", ids)
	}
}

func TestRequiredCapabilityError(t *testing.T) {
	err := RequireClientCapability(map[string]any{})
	var rpcErr *jsonrpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != MissingCapabilityCode {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(rpcErr.Data, &data); err != nil {
		t.Fatal(err)
	}
	if !HasServerCapability(data["requiredCapabilities"].(map[string]any)) {
		t.Fatal("missing required capabilities error data", data)
	}
}

func TestV1TaskNegotiation(t *testing.T) {
	capabilities := ServerTaskCapabilitiesV1{Requests: &TaskRequestCapabilitiesV1{Tools: &TaskToolCallCapabilitiesV1{Call: map[string]any{}}}}
	for _, test := range []struct {
		support      TaskSupport
		prefer, want bool
	}{
		{TaskSupportForbidden, true, false}, {TaskSupportOptional, false, false},
		{TaskSupportOptional, true, true}, {TaskSupportRequired, false, true},
	} {
		if got := ShouldCallToolAsTaskV1(capabilities, ToolExecutionV1{TaskSupport: test.support}, test.prefer); got != test.want {
			t.Errorf("support=%s prefer=%v got=%v", test.support, test.prefer, got)
		}
	}
	if ShouldCallToolAsTaskV1(ServerTaskCapabilitiesV1{}, ToolExecutionV1{TaskSupport: TaskSupportRequired}, true) {
		t.Fatal("task execution enabled without server capability")
	}
	params := CallToolAsTaskV1("work", nil)
	request := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": params}
	if err := ValidateWire("v1", "CallToolRequestV1Schema", request); err != nil {
		t.Fatal(err)
	}
}
