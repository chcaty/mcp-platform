package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
)

// RunTasksRequestStateRemoval ports the Tasks v2 requestState absence checks.
func RunTasksRequestStateRemoval(ctx context.Context, endpoint string, client *http.Client) []Check {
	created, err := taskRequest(ctx, client, endpoint, "tools/call", map[string]any{"name": "slow_compute", "arguments": map[string]any{"seconds": 60, "label": "request-state-removal"}}, 3301)
	if err != nil {
		return []Check{failure("tasks-request-state-removal-setup", "TasksRequestStateRemovalSetup", "Creates long-running task", err.Error())}
	}
	result := objectField(created.Body, "result")
	taskID, _ := result["taskId"].(string)
	if taskID == "" {
		return []Check{failure("tasks-request-state-removal-setup", "TasksRequestStateRemovalSetup", "Creates long-running task", "no taskId in tools/call response")}
	}
	defer func() {
		_, _ = taskRequest(ctx, client, endpoint, "tasks/cancel", map[string]any{"taskId": taskID}, 3303)
	}()
	creation := newCheck("tasks-create-result-no-request-state", "TasksCreateResultNoRequestState", "CreateTaskResult omits requestState", nil)
	if value, present := result["requestState"]; present {
		creation.Status, creation.ErrorMessage = "FAILURE", fmt.Sprintf("CreateTaskResult carries requestState: %v", value)
	}
	detailed := newCheck("tasks-get-detailed-no-request-state", "TasksGetDetailedNoRequestState", "DetailedTask omits requestState", nil)
	response, err := taskRequest(ctx, client, endpoint, "tasks/get", map[string]any{"taskId": taskID}, 3302)
	if err != nil {
		detailed.Status, detailed.ErrorMessage = "FAILURE", err.Error()
	} else {
		body := objectField(response.Body, "result")
		detailed.Details = map[string]any{"observedStatus": body["status"]}
		if value, present := body["requestState"]; present {
			detailed.Status, detailed.ErrorMessage = "FAILURE", fmt.Sprintf("DetailedTask carries requestState: %v", value)
		}
	}
	return []Check{creation, detailed}
}
