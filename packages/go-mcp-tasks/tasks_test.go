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

func validTask() map[string]any {
	return map[string]any{
		"resultType": "task", "taskId": "task-1", "status": "working",
		"createdAt": "2026-10-09T10:00:00Z", "lastUpdatedAt": "2026-10-09T10:01:00Z",
		"ttlMs": nil, "pollIntervalMs": json.Number("5000"),
	}
}

func hasIssue(issues []Issue, code string) bool {
	for _, issue := range issues {
		if issue.Code == code {
			return true
		}
	}
	return false
}

func TestCapabilityDeclarationAndRequestOptIn(t *testing.T) {
	server := ClientCapabilities()
	if !HasServerCapability(server) || len(InspectServerCapability(SpecVersion, server)) != 0 {
		t.Fatalf("valid server declaration = %+v", InspectServerCapability(SpecVersion, server))
	}
	params := map[string]any{"_meta": map[string]any{ClientCapabilitiesMetaKey: ClientCapabilities()}}
	if !HasClientCapability(params) || len(InspectClientCapability(params)) != 0 {
		t.Fatalf("valid per-request opt-in = %+v", InspectClientCapability(params))
	}
	if !hasIssue(InspectServerCapability("2025-11-25", server), "version") {
		t.Fatal("Tasks V2 declaration on an older protocol was accepted")
	}
	malformed := map[string]any{"extensions": map[string]any{ExtensionID: nil}}
	if HasServerCapability(malformed) || !hasIssue(InspectServerCapability(SpecVersion, malformed), "server-capability") {
		t.Fatal("malformed but present declaration was not reported")
	}
	if !hasIssue(InspectClientCapability(map[string]any{"_meta": map[string]any{
		ClientCapabilitiesMetaKey: malformed,
	}}), "client-capability") {
		t.Fatal("malformed client opt-in was not reported")
	}
	if MissingCapabilityCode != -32021 || MissingCapabilityErrorData()["requiredCapabilities"] == nil {
		t.Fatal("required capability error does not match the extension")
	}
}

func TestCreateTaskResultValidation(t *testing.T) {
	if issues := ValidateCreateTaskResult(validTask()); len(issues) != 0 {
		t.Fatalf("valid CreateTaskResult = %+v", issues)
	}
	tests := []struct {
		name, field, code string
		value             any
	}{
		{"wrong discriminator", "resultType", "result-type", "complete"},
		{"invalid status", "status", "status", "canceled"},
		{"invalid timestamp type", "createdAt", "timestamp", 123},
		{"fractional ttl", "ttlMs", "ttl", 1.5},
		{"unsafe ttl", "ttlMs", "ttl", json.Number("9007199254740992")},
		{"invalid poll", "pollIntervalMs", "poll-interval", "5000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			task := validTask()
			task[tt.field] = tt.value
			if !hasIssue(ValidateCreateTaskResult(task), tt.code) {
				t.Fatalf("missing %s issue", tt.code)
			}
		})
	}
	missingTTL := validTask()
	delete(missingTTL, "ttlMs")
	if !hasIssue(ValidateCreateTaskResult(missingTTL), "ttl") {
		t.Fatal("missing ttlMs was accepted")
	}
}

func TestDetailedTaskAndMethodValidation(t *testing.T) {
	tests := []struct {
		status, field, code string
	}{
		{"input_required", "inputRequests", "input-requests"},
		{"completed", "result", "result"},
		{"failed", "error", "error"},
	}
	for _, tt := range tests {
		t.Run(tt.status, func(t *testing.T) {
			task := validTask()
			task["resultType"] = "complete"
			task["status"] = tt.status
			if !hasIssue(ValidateGetTaskResult(task), tt.code) {
				t.Fatalf("missing %s issue", tt.code)
			}
			value := map[string]any{}
			if tt.status == "failed" {
				value = map[string]any{"code": -32603, "message": "failed"}
			}
			task[tt.field] = value
			if issues := ValidateGetTaskResult(task); len(issues) != 0 {
				t.Fatalf("valid %s task = %+v", tt.status, issues)
			}
		})
	}
	failed := validTask()
	failed["resultType"] = "complete"
	failed["status"] = "failed"
	failed["error"] = map[string]any{}
	if !hasIssue(ValidateGetTaskResult(failed), "error-code") {
		t.Fatal("failed task with incomplete JSON-RPC error was accepted")
	}
	if !hasIssue(ValidateTaskRequest(MethodUpdate, map[string]any{"taskId": "a"}), "input-responses") {
		t.Fatal("tasks/update without inputResponses was accepted")
	}
	if issues := ValidateTaskRequest(MethodCancel, map[string]any{"taskId": "a"}); len(issues) != 0 {
		t.Fatalf("valid cancel request = %+v", issues)
	}
	if !hasIssue(ValidateAck(map[string]any{}), "result-type") {
		t.Fatal("ack without resultType complete was accepted")
	}
}

func TestTaskStatusNotificationValidation(t *testing.T) {
	params := validTask()
	delete(params, "resultType")
	if issues := ValidateTaskNotification(params); len(issues) != 0 {
		t.Fatalf("valid task status notification = %+v", issues)
	}
	params["status"] = "failed"
	if !hasIssue(ValidateTaskNotification(params), "error") {
		t.Fatal("failed notification without error was accepted")
	}
}

func TestTypedServerResultsPreserveRequiredNullTTL(t *testing.T) {
	task := Task{
		TaskID: "task-1", Status: StatusWorking,
		CreatedAt: "2026-10-09T10:00:00Z", LastUpdatedAt: "2026-10-09T10:01:00Z",
	}
	created, err := NewCreateTaskResult(task)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(created)
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]any
	if err := json.Unmarshal(encoded, &object); err != nil {
		t.Fatal(err)
	}
	if _, present := object["ttlMs"]; !present || object["resultType"] != "task" {
		t.Fatalf("typed CreateTaskResult wire shape = %s", encoded)
	}
	completed := task
	completed.Status = StatusCompleted
	if _, err := NewGetTaskResult(completed, nil, nil, nil); err == nil {
		t.Fatal("completed task without result was accepted")
	}
	if _, err := NewGetTaskResult(completed, nil, map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	if NewAck().ResultType != "complete" {
		t.Fatal("ack discriminator differs from the Tasks specification")
	}
}

func TestWireValidatorRejectsPlatformCancellationAlias(t *testing.T) {
	result := validTask()
	result["status"] = "canceled"
	if len(ValidateCreateTaskResult(result)) == 0 {
		t.Fatal("platform cancellation alias must be adapted before SDK validation")
	}
}
