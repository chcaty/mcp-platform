package mcptasks

import (
	"encoding/json"
	"testing"
)

func TestCapabilityGuardsRejectMalformedSettings(t *testing.T) {
	for _, settings := range []any{nil, true, "tasks", []any{}, map[string]any{"future": true}} {
		capabilities := map[string]any{"extensions": map[string]any{ExtensionID: settings}}
		if HasServerCapability(capabilities) {
			t.Errorf("malformed settings %#v enabled Tasks", settings)
		}
		params := map[string]any{"_meta": map[string]any{ClientCapabilitiesMetaKey: capabilities}}
		if HasClientCapability(params) || !hasIssue(InspectClientCapability(params), "client-capability") {
			t.Errorf("malformed client settings %#v: guard=%v issues=%v", settings, HasClientCapability(params), InspectClientCapability(params))
		}
	}
}

func TestWireSchemaDoesNotInventTimestampOrIDConstraints(t *testing.T) {
	result := validTask()
	result["taskId"], result["createdAt"], result["lastUpdatedAt"] = "", "", "not-a-date"
	result["ttlMs"] = json.Number("1e3")
	if issues := ValidateCreateTaskResult(result); len(issues) != 0 {
		t.Fatalf("official string/integer schema accepts this shape: %v", issues)
	}
}

func TestNestedTaskInputMustMatchCoreRequestShape(t *testing.T) {
	result := validTask()
	result["status"], result["resultType"] = "input_required", "complete"
	for _, request := range []any{
		42,
		map[string]any{"method": "arbitrary", "params": map[string]any{}},
		map[string]any{"method": "sampling/createMessage", "params": map[string]any{}},
		map[string]any{"method": "elicitation/create", "params": map[string]any{"mode": "form", "message": "input"}},
	} {
		result["inputRequests"] = map[string]any{"input": request}
		if len(ValidateGetTaskResult(result)) == 0 {
			t.Errorf("malformed nested input accepted: %#v", request)
		}
	}
	params := map[string]any{"taskId": "task", "inputResponses": map[string]any{"input": map[string]any{"action": "bad"}}}
	if len(ValidateTaskRequest(MethodUpdate, params)) == 0 {
		t.Fatal("malformed tasks/update input response accepted")
	}
}
