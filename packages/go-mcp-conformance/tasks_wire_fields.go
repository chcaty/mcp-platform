package mcpconformance

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"time"
)

func taskRequest(ctx context.Context, client *http.Client, endpoint, method string, params map[string]any, id int) (rawRPCResult, error) {
	params["_meta"] = tasksMeta(true)
	return sendStatelessRPC(ctx, client, endpoint, "2026-07-28", method, params, id)
}

func taskWaitTerminal(ctx context.Context, client *http.Client, endpoint, taskID string) (map[string]any, error) {
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		response, err := taskRequest(ctx, client, endpoint, "tasks/get", map[string]any{"taskId": taskID}, 3200)
		if err != nil {
			return nil, err
		}
		if code := rpcErrorCode(response.Body); code != 0 {
			return nil, fmt.Errorf("tasks/get error %d", code)
		}
		result := objectField(response.Body, "result")
		if status, _ := result["status"].(string); status == "completed" || status == "failed" || status == "cancelled" {
			return result, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return nil, fmt.Errorf("task %s did not reach terminal status", taskID)
}

// RunTasksWireFields ports the optional SEP-2663 field and TTL checks.
func RunTasksWireFields(ctx context.Context, endpoint string, client *http.Client) []Check {
	checks := []Check{}
	response, err := taskRequest(ctx, client, endpoint, "tools/call", map[string]any{"name": "slow_compute", "arguments": map[string]any{"seconds": 1, "label": "wire-fields"}}, 3101)
	result := objectField(response.Body, "result")
	taskID, _ := result["taskId"].(string)
	fields := newCheck("tasks-wire-field-renames", "TasksWireFieldRenames", "CreateTaskResult uses ttlMs and pollIntervalMs", nil)
	if err != nil {
		fields.Status, fields.ErrorMessage = "FAILURE", err.Error()
	} else {
		if ttl, present := result["ttlMs"]; !present || (ttl != nil && !positiveInteger(ttl)) {
			fields.Status, fields.ErrorMessage = "FAILURE", "ttlMs must be null or positive integer"
		}
		if poll, present := result["pollIntervalMs"]; present && !positiveInteger(poll) {
			fields.Status, fields.ErrorMessage = "FAILURE", "pollIntervalMs must be positive integer"
		}
		if _, legacy := result["ttl"]; legacy {
			fields.Status, fields.ErrorMessage = "FAILURE", "legacy ttl field present"
		}
		if _, legacy := result["pollInterval"]; legacy {
			fields.Status, fields.ErrorMessage = "FAILURE", "legacy pollInterval field present"
		}
	}
	fields.Details = map[string]any{"ttlMs": result["ttlMs"], "pollIntervalMs": result["pollIntervalMs"]}
	checks = append(checks, fields)
	early := newCheck("tasks-no-early-ttl-expiry", "TasksNoEarlyTtlExpiry", "Task remains accessible before TTL expires", nil)
	if taskID == "" {
		early.Status, early.ErrorMessage = "FAILURE", "Not testable: task creation returned no taskId"
	} else {
		_, waitErr := taskWaitTerminal(ctx, client, endpoint, taskID)
		if waitErr == nil {
			select {
			case <-ctx.Done():
				waitErr = ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
		if waitErr == nil {
			var after rawRPCResult
			after, waitErr = taskRequest(ctx, client, endpoint, "tasks/get", map[string]any{"taskId": taskID}, 3102)
			if waitErr == nil && objectField(after.Body, "result")["taskId"] != taskID {
				waitErr = fmt.Errorf("tasks/get returned different taskId")
			}
		}
		if waitErr != nil {
			early.Status, early.ErrorMessage = "FAILURE", waitErr.Error()
		}
	}
	checks = append(checks, early)
	metaCheck := newCheck("tasks-no-related-task-meta-on-inlined-result", "TasksNoRelatedTaskMetaOnInlinedResult", "Inlined result omits legacy related-task metadata", nil)
	second, secondErr := taskRequest(ctx, client, endpoint, "tools/call", map[string]any{"name": "slow_compute", "arguments": map[string]any{"seconds": 1, "label": "wire-fields-meta"}}, 3103)
	secondID, _ := objectField(second.Body, "result")["taskId"].(string)
	if secondErr != nil || secondID == "" {
		metaCheck.Status, metaCheck.ErrorMessage = "FAILURE", "Not testable: second task was not created"
	} else {
		terminal, waitErr := taskWaitTerminal(ctx, client, endpoint, secondID)
		if waitErr != nil {
			metaCheck.Status, metaCheck.ErrorMessage = "FAILURE", waitErr.Error()
		} else {
			meta := objectField(objectField(terminal, "result"), "_meta")
			if _, legacy := meta["io.modelcontextprotocol/related-task"]; legacy {
				metaCheck.Status, metaCheck.ErrorMessage = "FAILURE", "legacy related-task metadata present"
			}
		}
	}
	checks = append(checks, metaCheck)
	return checks
}

func positiveInteger(value any) bool {
	number, ok := value.(float64)
	return ok && number > 0 && math.Trunc(number) == number
}
