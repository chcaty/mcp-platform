package mcptasks

import (
	"encoding/json"
	"os"
	"testing"
)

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

// The fixtures are generated locally and evaluated by the pinned SDK. The
// canonical protocol is stricter than that SDK for form requestedSchema.
func TestPinnedSDKSchemaCompatibility(t *testing.T) {
	data, err := os.ReadFile("testdata/upstream-schema-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var snapshot struct {
		Commit string
		Cases  []struct {
			Generation, Schema, Label string
			Value                     any
			Valid                     bool
		}
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Commit != "899c1bbc869567670093face3591b39c28ce3219" {
		t.Fatal("unexpected upstream commit", snapshot.Commit)
	}
	covered := map[string]map[string]bool{"v1": {}, "v2": {}}
	differences := map[string]bool{
		"v2/ElicitRequestV2Schema/sample":                                                false,
		"v2/ElicitRequestV2Schema/method=\"elicitation/create\"":                         false,
		"v2/ElicitRequestV2Schema/params={\"message\":\"value\",\"requestedSchema\":{}}": false,
		"v2/ElicitRequestV2Schema/extension fields":                                      false,
	}
	seenDifferences := map[string]bool{}
	for _, test := range snapshot.Cases {
		key := test.Generation + "/" + test.Schema + "/" + test.Label
		t.Run(key, func(t *testing.T) {
			expected := test.Valid
			if normative, differs := differences[key]; differs {
				if normative == test.Valid {
					t.Fatal("documented SDK/canonical difference no longer differs")
				}
				expected = normative
				seenDifferences[key] = true
			}
			err := ValidateWire(test.Generation, test.Schema, test.Value)
			if (err == nil) != expected {
				t.Fatalf("valid=%v, canonical=%v, pinned SDK=%v: %v", err == nil, expected, test.Valid, err)
			}
		})
		covered[test.Generation][test.Schema] = true
	}
	if len(seenDifferences) != len(differences) {
		t.Fatalf("documented SDK differences exercised=%d, want %d", len(seenDifferences), len(differences))
	}
	for generation, expected := range map[string]int{"v1": 26, "v2": 39} {
		names, err := WireSchemaNames(generation)
		if err != nil {
			t.Fatal(err)
		}
		if len(names) != expected {
			t.Fatalf("%s schemas=%d, want %d", generation, len(names), expected)
		}
		for _, name := range names {
			if !covered[generation][name] {
				t.Errorf("no official acceptance cases for %s/%s", generation, name)
			}
		}
	}
}

func TestTaskInputUsesCanonicalFormSchema(t *testing.T) {
	result := validTask()
	result["status"], result["resultType"] = "input_required", "complete"
	for _, test := range []struct {
		name   string
		schema map[string]any
		valid  bool
	}{
		{"empty", map[string]any{}, false},
		{"missing properties", map[string]any{"type": "object"}, false},
		{"invalid property", map[string]any{"type": "object", "properties": map[string]any{"confirm": map[string]any{"type": "object"}}}, false},
		{"boolean form", map[string]any{"type": "object", "properties": map[string]any{"confirm": map[string]any{"type": "boolean"}}}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			result["inputRequests"] = map[string]any{"approval": map[string]any{"method": "elicitation/create", "params": map[string]any{"message": "Approve?", "requestedSchema": test.schema}}}
			if issues := ValidateGetTaskResult(result); (len(issues) == 0) != test.valid {
				t.Fatalf("valid=%v, want %v: %v", len(issues) == 0, test.valid, issues)
			}
		})
	}
}
