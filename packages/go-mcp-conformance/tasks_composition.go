package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// RunTasksMRTRComposition ports the end-to-end SEP-2322 to SEP-2663
// escalation fixture: synchronous input gathering followed by task creation.
func RunTasksMRTRComposition(ctx context.Context, endpoint string, client *http.Client) []Check {
	check := newCheck("sep-2663-mrtr-synchronous-before-task-creation", "TasksMRTRComposition", "MRTR gathers input before final round creates a task", nil)
	errors := []string{}
	first, err := taskRequest(ctx, client, endpoint, "tools/call", map[string]any{"name": "test_tool_with_task", "arguments": map[string]any{}}, 3701)
	if err != nil {
		check.Status, check.ErrorMessage = "FAILURE", err.Error()
		return []Check{check}
	}
	r1 := objectField(first.Body, "result")
	if r1["resultType"] != "input_required" {
		errors = append(errors, "round 1 is not input_required")
	}
	if _, present := r1["taskId"]; present {
		errors = append(errors, "round 1 carries taskId")
	}
	requests := objectField(r1, "inputRequests")
	key := ""
	for name := range requests {
		key = name
		break
	}
	if key == "" {
		errors = append(errors, "round 1 has no inputRequests")
	}
	if key != "" {
		params := map[string]any{
			"name":           "test_tool_with_task",
			"arguments":      map[string]any{},
			"inputResponses": map[string]any{key: map[string]any{"action": "accept", "content": map[string]any{"name": "Alice"}}},
		}
		if state, present := r1["requestState"]; present {
			params["requestState"] = state
		}
		second, requestErr := taskRequest(ctx, client, endpoint, "tools/call", params, 3702)
		if requestErr != nil {
			errors = append(errors, requestErr.Error())
		} else {
			r2 := objectField(second.Body, "result")
			taskID, _ := r2["taskId"].(string)
			if r2["resultType"] != "task" || taskID == "" {
				errors = append(errors, "round 2 is not a CreateTaskResult")
			}
			if _, present := r2["requestState"]; present {
				errors = append(errors, "round 2 carries requestState")
			}
			if _, present := r2["inputRequests"]; present {
				errors = append(errors, "round 2 carries inputRequests")
			}
			if taskID != "" {
				terminal, waitErr := taskWaitTerminal(ctx, client, endpoint, taskID)
				if waitErr != nil {
					errors = append(errors, waitErr.Error())
				} else {
					if terminal["status"] != "completed" {
						errors = append(errors, "final task is not completed")
					}
					content, _ := objectField(terminal, "result")["content"].([]any)
					text := ""
					if len(content) > 0 {
						if first, ok := content[0].(map[string]any); ok {
							text, _ = first["text"].(string)
						}
					}
					if !strings.Contains(text, "Alice") {
						errors = append(errors, fmt.Sprintf("task result does not contain Alice: %q", text))
					}
				}
			}
		}
	}
	if len(errors) > 0 {
		check.Status, check.ErrorMessage = "FAILURE", strings.Join(errors, "; ")
	}
	return []Check{check}
}
