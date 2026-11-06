package node

import (
	"errors"
	"fmt"
	"maps"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/mcptasks"
)

// The signed route selects V1. Modern requests negotiate V2. Older callers
// with neither signal use the platform's permissive response format.
type taskResponseFormat struct {
	method     string
	generation string
}

func taskResponseFor(method, protocolVersion, routeGeneration string) taskResponseFormat {
	format := taskResponseFormat{method: method}
	switch {
	case routeGeneration == "v1":
		format.generation = "v1"
	case protocolVersion >= mcptasks.SpecVersion:
		format.generation = "v2"
	}
	return format
}

func (f taskResponseFormat) validate(object map[string]any) error {
	switch f.generation {
	case "v1":
		schema := map[string]string{
			mcptasks.MethodGet:      "GetTaskResultV1Schema",
			mcptasks.MethodCancel:   "CancelTaskResultV1Schema",
			mcptasks.MethodResultV1: "TaskResultV1Schema",
		}[f.method]
		if err := mcptasks.ValidateWire("v1", schema, object); err != nil {
			return fmt.Errorf("Invalid downstream Tasks V1 result: %w", err)
		}
	case "v2":
		schema := map[string]string{
			mcptasks.MethodGet:    "GetTaskResultV2Schema",
			mcptasks.MethodCancel: "CancelTaskResultV2Schema",
			mcptasks.MethodUpdate: "UpdateTaskResultV2Schema",
		}[f.method]
		if err := mcptasks.ValidateWire("v2", schema, object); err != nil {
			return fmt.Errorf("Invalid downstream Tasks V2 result: %w", err)
		}
	}
	return nil
}

// cachedSnapshot accepts only a terminal get response. Stored task IDs can be
// from an older token, so always return the current caller's public ID.
func (f taskResponseFormat) cachedSnapshot(record *contracts.TaskRecord, publicID string) map[string]any {
	if f.method != mcptasks.MethodGet || record == nil || !contracts.IsTerminalTaskStatus(record.Status) {
		return nil
	}
	object, ok := record.Result.(map[string]any)
	if !ok || f.validate(object) != nil {
		return nil
	}
	status, _ := object["status"].(string)
	if contracts.NormalizeTaskStatus(status) != contracts.NormalizeTaskStatus(record.Status) {
		return nil
	}
	result := maps.Clone(object)
	result["taskId"] = publicID
	return result
}

type taskResponse struct {
	value any
	// Only a task snapshot can update the task store and replica load counts.
	observedStatus string
}

func (f taskResponseFormat) fromDownstream(raw any, downstreamID, publicID string) (taskResponse, error) {
	object, ok := raw.(map[string]any)
	if !ok {
		if f.generation != "" {
			return taskResponse{}, errors.New("Downstream Tasks result must be an object")
		}
		return taskResponse{value: raw}, nil
	}
	object = contracts.NormalizeLegacyTaskResult(object)
	if err := f.validate(object); err != nil {
		return taskResponse{}, err
	}
	// V1 cancel returns a snapshot. V2 cancel/update return acknowledgements,
	// whose extension fields (including "status") carry no task state.
	snapshot := f.method == mcptasks.MethodGet || f.generation == "v1" && f.method == mcptasks.MethodCancel
	if f.generation != "" && snapshot && object["taskId"] != downstreamID {
		return taskResponse{}, errors.New("Downstream returned a different task ID")
	}
	result := make(map[string]any, len(object))
	maps.Copy(result, object)
	if _, hasID := result["taskId"]; hasID && f.method != mcptasks.MethodResultV1 {
		result["taskId"] = publicID
	}
	reply := taskResponse{value: result}
	if snapshot || f.generation == "" && object["resultType"] != "complete" {
		if status, _ := result["status"].(string); contracts.IsTaskStatus(status) {
			reply.observedStatus = contracts.NormalizeTaskStatus(status)
		}
	}
	return reply, nil
}
