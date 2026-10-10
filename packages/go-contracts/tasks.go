package contracts

import (
	"maps"
	"time"

	"github.com/mcp-platform/mcpprotocol/protocolschema"
	"github.com/mcp-platform/mcptasks"
)

// Tasks V2 compatibility constants reuse the SDK's protocol definitions.
const (
	// TasksExtensionID is the extension key that enables the Tasks V2 flow.
	TasksExtensionID = mcptasks.ExtensionID
	// ClientCapabilitiesMetaKey is the `_meta` key carrying client capabilities.
	ClientCapabilitiesMetaKey = mcptasks.ClientCapabilitiesMetaKey
	// TasksExtensionScope mirrors the required-scope/authorization id used when a
	// tool publication binds a task call.
	TasksExtensionScope = mcptasks.ExtensionID
)

// IsTaskStatus reports whether a status may be taken from a downstream server.
// Besides the extension vocabulary it accepts the platform's own pre-alignment
// spelling (TaskStatusLegacyCanceled), so a server written against the older
// integration guide is still understood. Use NormalizeTaskStatus before storing
// or re-emitting the value.
func IsTaskStatus(status string) bool {
	return mcptasks.Status(status).Valid() || status == TaskStatusLegacyCanceled
}

// NormalizeTaskStatus maps an accepted status onto its canonical spelling, so
// the legacy alias never reaches the store or a response.
func NormalizeTaskStatus(status string) string {
	if status == TaskStatusLegacyCanceled {
		return TaskStatusCancelled
	}
	return status
}

// IsTaskCompletionAck reports whether a reply is the `resultType: "complete"`
// acknowledgement SEP-2322 defines for a request that has nothing left to
// report. The Tasks extension uses it to answer a cancellation, and it carries
// no status member — so the caller, which knows what it asked for, has to record
// the outcome itself.
func IsTaskCompletionAck(result map[string]any) bool {
	return mcptasks.ValidateWire("v2", "CancelTaskResultV2Schema", result) == nil
}

// HasTaskClientCapability reports whether a request's params declare the tasks
// client capability, mirroring `hasTaskClientCapabilityV2`.
//
// Malformed or missing containers are false rather than an error: a caller that
// cannot express the capability has not declared it.
//
// Deprecated: use mcptasks.HasClientCapability.
func HasTaskClientCapability(params any) bool {
	return mcptasks.HasClientCapability(params)
}

// HasTaskServerCapability reports whether a server capability envelope declares
// the tasks extension, mirroring `hasTaskServerCapabilityV2`.
//
// Deprecated: use mcptasks.HasServerCapability.
func HasTaskServerCapability(capabilities map[string]any) bool {
	return mcptasks.HasServerCapability(capabilities)
}

// CreateTaskResult is the platform's view of a Tasks result for lifetime
// calculations and forwarding. The wire DTO is mcptasks.CreateTaskResult.
type CreateTaskResult struct {
	Generation  string
	TaskID      string
	Status      string
	CreatedAt   string
	CreatedAtMs int64
	// HasCreatedAt reports whether createdAt parsed as a timestamp.
	HasCreatedAt bool
	// TTLMs is the downstream's own task lifetime; nil means unlimited.
	TTLMs *int64
	// Result is the whole result, preserved so the caller can be answered with
	// everything the downstream sent apart from the rewritten task id.
	Result map[string]any
}

// ParseCreateTaskResult recognizes a CreateTaskResultV2 and returns nil for
// anything else, mirroring `isCreateTaskResultV2`.
//
// It is deliberately as strict as the Zod schema it replaces: a result missing
// `resultType`, a status, or a `ttlMs` member (which must be present and either
// an integer or null) is not a task result. Treating a malformed result as a
// task would park the caller on a task id no server ever issued.
func ParseCreateTaskResult(value any) *CreateTaskResult {
	object, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	object = NormalizeLegacyTaskResult(object)
	if err := mcptasks.ValidateWire("v2", "CreateTaskResultV2Schema", object); err != nil {
		return nil
	}
	taskID, _ := object["taskId"].(string)
	createdAt, _ := object["createdAt"].(string)
	status, _ := object["status"].(string)
	rawTTL := object["ttlMs"]
	var ttl *int64
	if rawTTL != nil {
		value, ok := integerValue(rawTTL)
		if !ok {
			return nil
		}
		ttl = &value
	}

	result := &CreateTaskResult{Generation: "v2", TaskID: taskID, Status: status, CreatedAt: createdAt, TTLMs: ttl, Result: object}
	if parsed, ok := ParseTimestampMillis(createdAt); ok {
		result.CreatedAtMs = parsed
		result.HasCreatedAt = true
	}
	return result
}

// ParseCreateTaskResultV1 projects a legacy task lifetime for platform routing
// while preserving the nested wire result. It does not convert V1 to V2.
func ParseCreateTaskResultV1(value any) *CreateTaskResult {
	object, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	task, ok := object["task"].(map[string]any)
	if !ok {
		return nil
	}
	normalized := NormalizeLegacyTaskResult(task)
	object = maps.Clone(object)
	object["task"] = normalized
	if mcptasks.ValidateWire("v1", "CreateTaskResultV1Schema", object) != nil {
		return nil
	}
	result := &CreateTaskResult{Generation: "v1", Result: object}
	result.TaskID, _ = normalized["taskId"].(string)
	result.Status, _ = normalized["status"].(string)
	result.CreatedAt, _ = normalized["createdAt"].(string)
	result.CreatedAtMs, result.HasCreatedAt = ParseTimestampMillis(result.CreatedAt)
	if normalized["ttl"] != nil {
		ttl, ok := integerValue(normalized["ttl"])
		if !ok {
			return nil
		}
		result.TTLMs = &ttl
	}
	return result
}

// integerValue accepts the numeric shapes a JSON integer arrives in: a decoded
// float64, an explicit Go int, or a json.Number when the caller decoded with
// UseNumber.
//
// A quoted number is not one of them. The Zod schema this replaces is
// `z.number()`, so a peer that sends `"ttlMs": "1000"` is not producing a task
// result, and accepting it here would make the platform answer on a task the
// other side never declared.
func integerValue(value any) (int64, bool) {
	return protocolschema.SafeInteger(value)
}

// NormalizeLegacyTaskResult adapts the platform's historic cancellation spelling
// before SDK validation. It clones changed data and preserves all other fields.
func NormalizeLegacyTaskResult(result map[string]any) map[string]any {
	if result["status"] != TaskStatusLegacyCanceled {
		return result
	}
	normalized := maps.Clone(result)
	normalized["status"] = TaskStatusCancelled
	return normalized
}

// ParseTimestampMillis parses an RFC3339 timestamp into Unix milliseconds. It
// reports false for an unparsable value rather than inventing a time.
func ParseTimestampMillis(value string) (int64, bool) {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		// The TypeScript `Date.parse` also accepts a plain date, so accept the
		// date-only form too instead of failing a downstream that sends one.
		parsed, err = time.Parse("2006-01-02", value)
		if err != nil {
			return 0, false
		}
	}
	return parsed.UnixMilli(), true
}
