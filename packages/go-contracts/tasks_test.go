package contracts

import (
	"encoding/json"
	"testing"
)

func TestHasTaskClientCapability(t *testing.T) {
	t.Parallel()
	declared := map[string]any{
		"params": map[string]any{
			"_meta": map[string]any{
				ClientCapabilitiesMetaKey: map[string]any{
					"extensions": map[string]any{TasksExtensionID: map[string]any{}},
				},
			},
		},
	}
	if !HasTaskClientCapability(declared["params"]) {
		t.Fatal("a declared tasks capability must be recognized")
	}

	for _, malformed := range []any{
		nil,
		"params",
		map[string]any{},
		map[string]any{"_meta": "not an object"},
		map[string]any{"_meta": map[string]any{}},
		map[string]any{"_meta": map[string]any{ClientCapabilitiesMetaKey: "not an object"}},
		map[string]any{"_meta": map[string]any{ClientCapabilitiesMetaKey: map[string]any{}}},
		// A different extension does not imply tasks.
		map[string]any{"_meta": map[string]any{ClientCapabilitiesMetaKey: map[string]any{
			"extensions": map[string]any{"io.modelcontextprotocol/ui": map[string]any{}},
		}}},
	} {
		if HasTaskClientCapability(malformed) {
			t.Errorf("malformed capability %#v must not count as declaring tasks", malformed)
		}
	}
}

func TestHasTaskServerCapability(t *testing.T) {
	t.Parallel()
	if !HasTaskServerCapability(map[string]any{
		"tools":      map[string]any{},
		"extensions": map[string]any{TasksExtensionID: map[string]any{}},
	}) {
		t.Fatal("a declared server capability must be recognized")
	}
	if HasTaskServerCapability(map[string]any{"tools": map[string]any{}}) {
		t.Fatal("no extensions member means no tasks capability")
	}
	if HasTaskServerCapability(map[string]any{"extensions": map[string]any{TasksExtensionID: nil}}) {
		t.Fatal("a nil extension value must not enable Tasks")
	}
}

func TestParseCreateTaskResult(t *testing.T) {
	t.Parallel()
	valid := map[string]any{
		"resultType":    "task",
		"taskId":        "downstream-1",
		"status":        TaskStatusWorking,
		"createdAt":     "2025-01-15T00:00:00.000Z",
		"lastUpdatedAt": "2025-01-15T00:00:00.000Z",
		"ttlMs":         float64(60000),
	}
	parsed := ParseCreateTaskResult(valid)
	if parsed == nil {
		t.Fatal("a CreateTaskResultV2 must be recognized")
	}
	if parsed.TaskID != "downstream-1" || parsed.Status != TaskStatusWorking {
		t.Fatalf("parsed = %+v", parsed)
	}
	if parsed.TTLMs == nil || *parsed.TTLMs != 60000 {
		t.Fatalf("ttlMs = %v, want 60000", parsed.TTLMs)
	}
	if !parsed.HasCreatedAt || parsed.CreatedAtMs == 0 {
		t.Fatalf("createdAt was not parsed: %+v", parsed)
	}

	// `ttlMs: null` is legal and means "the downstream declares no lifetime".
	withNullTTL := map[string]any{
		"resultType": "task", "taskId": "d", "status": TaskStatusWorking,
		"createdAt": "2025-01-15T00:00:00Z", "lastUpdatedAt": "2025-01-15T00:00:00Z", "ttlMs": nil,
	}
	if parsed := ParseCreateTaskResult(withNullTTL); parsed == nil || parsed.TTLMs != nil {
		t.Fatalf("ttlMs null must be accepted: %+v", parsed)
	}

	// Everything the Zod schema requires is enforced, because treating a
	// malformed result as a task would park the caller on an id no server issued.
	for field, value := range map[string]any{
		"resultType":    "not-a-task",
		"taskId":        nil,
		"status":        "unknown",
		"createdAt":     nil,
		"lastUpdatedAt": nil,
	} {
		broken := map[string]any{}
		for key, original := range valid {
			broken[key] = original
		}
		broken[field] = value
		if ParseCreateTaskResult(broken) != nil {
			t.Errorf("%s=%v must not be recognized as a task result", field, value)
		}
	}

	// A missing ttlMs is not the same as null.
	missingTTL := map[string]any{}
	for key, original := range valid {
		if key != "ttlMs" {
			missingTTL[key] = original
		}
	}
	if ParseCreateTaskResult(missingTTL) != nil {
		t.Error("a task result without ttlMs must not be recognized")
	}
	// A non-integer ttlMs is rejected.
	fractional := map[string]any{}
	for key, original := range valid {
		fractional[key] = original
	}
	fractional["ttlMs"] = 1.5
	if ParseCreateTaskResult(fractional) != nil {
		t.Error("a fractional ttlMs must not be recognized")
	}
	// A quoted number is a string, and the Zod schema this replaces is
	// `z.number()`: accepting it would make the platform answer on a task the
	// downstream never declared as one.
	for _, quoted := range []any{"1000", json.Number("1000")} {
		quotedTTL := map[string]any{}
		for key, original := range valid {
			quotedTTL[key] = original
		}
		quotedTTL["ttlMs"] = quoted
		parsedQuoted := ParseCreateTaskResult(quotedTTL)
		switch quoted.(type) {
		case string:
			if parsedQuoted != nil {
				t.Errorf("ttlMs = %#v must not be recognized as a task result", quoted)
			}
		default:
			// json.Number is a real number for a decoder configured with
			// UseNumber, so it stays accepted.
			if parsedQuoted == nil || parsedQuoted.TTLMs == nil || *parsedQuoted.TTLMs != 1000 {
				t.Errorf("ttlMs = %#v must parse as the number 1000, got %+v", quoted, parsedQuoted)
			}
		}
	}

	for _, other := range []any{nil, "task", 7, []any{}, map[string]any{"content": []any{}}} {
		if ParseCreateTaskResult(other) != nil {
			t.Errorf("%#v must not be recognized as a task result", other)
		}
	}
}

func TestParseTimestampMillis(t *testing.T) {
	t.Parallel()
	if millis, ok := ParseTimestampMillis("2025-01-15T00:00:00Z"); !ok || millis != 1736899200000 {
		t.Fatalf("millis = %d (%v), want 1736899200000", millis, ok)
	}
	if millis, ok := ParseTimestampMillis("2025-01-15"); !ok || millis != 1736899200000 {
		t.Fatalf("date-only millis = %d (%v)", millis, ok)
	}
	if _, ok := ParseTimestampMillis("not a date"); ok {
		t.Fatal("an unparsable timestamp must not produce a time")
	}
	if _, ok := ParseTimestampMillis(""); ok {
		t.Fatal("an empty timestamp must not produce a time")
	}
}

// The Tasks extension spells the terminal cancellation "cancelled"
// (io.modelcontextprotocol/tasks, SEP-2663). The platform used to write the
// American "canceled", which no conformant peer sends: a downstream result
// carrying it was not even recognized as a task.
func TestTaskStatusVocabularyIsTheExtensionSpelling(t *testing.T) {
	t.Parallel()
	if TaskStatusCancelled != "cancelled" {
		t.Fatalf("TaskStatusCancelled = %q, want the extension spelling", TaskStatusCancelled)
	}
	for _, status := range []string{
		TaskStatusWorking, TaskStatusInputRequired, TaskStatusCompleted, TaskStatusFailed, TaskStatusCancelled,
	} {
		if !IsTaskStatus(status) {
			t.Errorf("%q must be accepted", status)
		}
		if got := NormalizeTaskStatus(status); got != status {
			t.Errorf("NormalizeTaskStatus(%q) = %q, want it unchanged", status, got)
		}
	}

	// The spelling the platform itself shipped is accepted from a peer — the
	// integration guide told server authors to send it — but normalized, so it is
	// never stored or re-emitted.
	if !IsTaskStatus(TaskStatusLegacyCanceled) {
		t.Fatal("the legacy spelling must still be accepted from a peer")
	}
	if got := NormalizeTaskStatus(TaskStatusLegacyCanceled); got != TaskStatusCancelled {
		t.Fatalf("NormalizeTaskStatus(legacy) = %q, want %q", got, TaskStatusCancelled)
	}

	for _, status := range []string{"", "unknown", "cancel", "CANCELLED", "Cancelled"} {
		if IsTaskStatus(status) {
			t.Errorf("%q must be rejected", status)
		}
	}
}

// A row written before the alignment must still count as terminal: that is the
// condition letting a poll be answered from the store instead of going back
// downstream for a task that already ended, and it is what keeps those rows out
// of the active-task count.
func TestIsTerminalTaskStatusRecognizesTheLegacySpelling(t *testing.T) {
	t.Parallel()
	if !IsTerminalTaskStatus(TaskStatusLegacyCanceled) {
		t.Fatal("a legacy cancelled row must stay terminal")
	}
	for _, terminal := range []string{TaskStatusCompleted, TaskStatusFailed, TaskStatusCancelled} {
		if !IsTerminalTaskStatus(terminal) {
			t.Errorf("%q must be terminal", terminal)
		}
	}
	for _, active := range []string{TaskStatusWorking, TaskStatusInputRequired, "", "banana"} {
		if IsTerminalTaskStatus(active) {
			t.Errorf("%q must not be terminal", active)
		}
	}
}

func TestParseCreateTaskResultNormalizesTheCancelledSpelling(t *testing.T) {
	t.Parallel()
	taskResult := func(status string) map[string]any {
		return map[string]any{
			"resultType": "task", "taskId": "d", "status": status,
			"createdAt": "2025-01-15T00:00:00Z", "lastUpdatedAt": "2025-01-15T00:00:00Z",
			"ttlMs": float64(1000),
		}
	}
	parsed := ParseCreateTaskResult(taskResult(TaskStatusCancelled))
	if parsed == nil || parsed.Status != TaskStatusCancelled {
		t.Fatalf("cancelled result = %+v", parsed)
	}
	legacy := ParseCreateTaskResult(taskResult(TaskStatusLegacyCanceled))
	if legacy == nil || legacy.Status != TaskStatusCancelled {
		t.Fatalf("a legacy cancelled result must parse as the canonical status: %+v", legacy)
	}
	if unknown := ParseCreateTaskResult(taskResult("banana")); unknown != nil {
		t.Fatalf("an unknown status must not be recognized as a task: %+v", unknown)
	}
}

// The cancellation acknowledgement carries no status, so the gateway has to
// recognize the result type itself.
func TestIsTaskCompletionAck(t *testing.T) {
	t.Parallel()
	if !IsTaskCompletionAck(map[string]any{"resultType": "complete"}) {
		t.Fatal("resultType complete is the acknowledgement")
	}
	for _, other := range []map[string]any{
		nil, {}, {"resultType": ""}, {"resultType": "task"}, {"resultType": "input_required"},
		{"resultType": "complete", "_meta": true},
	} {
		if IsTaskCompletionAck(other) {
			t.Errorf("%#v must not be a completion acknowledgement", other)
		}
	}
}

func TestNormalizeLegacyTaskResultPreservesCallerAndMetadata(t *testing.T) {
	meta := map[string]any{"vendor/trace": "original"}
	legacy := map[string]any{"status": TaskStatusLegacyCanceled, "_meta": meta, "vendor/data": "preserved"}
	normalized := NormalizeLegacyTaskResult(legacy)
	if legacy["status"] != TaskStatusLegacyCanceled || normalized["status"] != TaskStatusCancelled || normalized["vendor/data"] != "preserved" {
		t.Fatalf("normalization changed caller or dropped fields: %+v -> %+v", legacy, normalized)
	}
	if normalized["_meta"].(map[string]any)["vendor/trace"] != "original" {
		t.Fatal("metadata lost during compatibility adaptation")
	}
}
