package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

func taskCreate(ctx context.Context, client *http.Client, endpoint, name string, args map[string]any, id int) (map[string]any, error) {
	response, err := taskRequest(ctx, client, endpoint, "tools/call", map[string]any{"name": name, "arguments": args}, id)
	if err != nil {
		return nil, err
	}
	if code := rpcErrorCode(response.Body); code != 0 {
		return nil, fmt.Errorf("tools/call error %d", code)
	}
	return objectField(response.Body, "result"), nil
}

func taskCancel(ctx context.Context, client *http.Client, endpoint, taskID string, id int) (map[string]any, error) {
	response, err := taskRequest(ctx, client, endpoint, "tasks/cancel", map[string]any{"taskId": taskID}, id)
	if err != nil {
		return nil, err
	}
	if code := rpcErrorCode(response.Body); code != 0 {
		return nil, fmt.Errorf("tasks/cancel error %d", code)
	}
	return objectField(response.Body, "result"), nil
}

func taskCreateTimestampValid(value any) bool {
	stamp, ok := value.(string)
	if !ok {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, stamp)
	return err == nil
}

func taskCancelAckValid(ack map[string]any) bool {
	if ack["resultType"] != "complete" {
		return false
	}
	for _, key := range []string{"taskId", "status", "result", "error", "inputRequests"} {
		if _, present := ack[key]; present {
			return false
		}
	}
	return true
}

// RunTasksLifecycle ports the optional SEP-2663 lifecycle fixture.
func RunTasksLifecycle(ctx context.Context, endpoint string, client *http.Client) []Check {
	checks := []Check{}
	syncResult, err := taskCreate(ctx, client, endpoint, "greet", map[string]any{"name": "World"}, 3601)
	syncCheck := newCheck("tasks-sync-tool-call", "TasksSyncToolCall", "Sync-only tool returns complete ToolResult", nil)
	if err != nil || syncResult["resultType"] == "task" || syncResult["taskId"] != nil || syncResult["content"] == nil {
		syncCheck.Status, syncCheck.ErrorMessage = "FAILURE", fmt.Sprintf("sync tool result invalid: %v", err)
	}
	checks = append(checks, syncCheck)
	created, err := taskCreate(ctx, client, endpoint, "slow_compute", map[string]any{"seconds": 2, "label": "lifecycle-create"}, 3602)
	workingID, _ := created["taskId"].(string)
	creation := newCheck("sep-2663-result-type-task-on-create", "TasksServerTaskCreation", "Task-supporting tool returns flat CreateTaskResult", nil)
	if err != nil || created["resultType"] != "task" || workingID == "" || created["status"] == nil || created["task"] != nil || created["result"] != nil || created["error"] != nil || created["inputRequests"] != nil || !taskCreateTimestampValid(created["createdAt"]) || !taskCreateTimestampValid(created["lastUpdatedAt"]) {
		creation.Status, creation.ErrorMessage = "FAILURE", fmt.Sprintf("CreateTaskResult invalid: %v", err)
	}
	checks = append(checks, creation)
	working := newCheck("sep-2663-tasks-get-status-working", "TasksGetDuringWorking", "Active task is retrievable with status", nil)
	if workingID == "" {
		working.Status, working.ErrorMessage = "FAILURE", "Not testable: no task created"
	} else {
		response, getErr := taskRequest(ctx, client, endpoint, "tasks/get", map[string]any{"taskId": workingID}, 3603)
		result := objectField(response.Body, "result")
		if getErr != nil || result["taskId"] != workingID || result["status"] == nil {
			working.Status, working.ErrorMessage = "FAILURE", fmt.Sprintf("tasks/get active task invalid: %v", getErr)
		}
	}
	checks = append(checks, working)
	completed := newCheck("sep-2663-tasks-get-status-completed", "TasksGetTerminalInlinedResult", "Completed task inlines ToolResult content", nil)
	if workingID == "" {
		completed.Status, completed.ErrorMessage = "FAILURE", "Not testable: no task created"
	} else {
		terminal, waitErr := taskWaitTerminal(ctx, client, endpoint, workingID)
		content, _ := objectField(terminal, "result")["content"].([]any)
		if waitErr != nil || terminal["status"] != "completed" || len(content) == 0 {
			completed.Status, completed.ErrorMessage = "FAILURE", fmt.Sprintf("completed task invalid: %v", waitErr)
		}
	}
	checks = append(checks, completed)
	toolError := newCheck("sep-2663-tool-error-uses-completed-status", "TasksToolErrorCompletedIsError", "Tool execution error completes with result.isError", nil)
	failing, err := taskCreate(ctx, client, endpoint, "failing_job", map[string]any{}, 3604)
	failingID, _ := failing["taskId"].(string)
	if err != nil || failingID == "" {
		toolError.Status, toolError.ErrorMessage = "FAILURE", "failing_job did not create a task"
	} else {
		terminal, waitErr := taskWaitTerminal(ctx, client, endpoint, failingID)
		if waitErr != nil || terminal["status"] != "completed" || objectField(terminal, "result")["isError"] != true {
			toolError.Status, toolError.ErrorMessage = "FAILURE", fmt.Sprintf("tool error task invalid: %v", waitErr)
		}
	}
	checks = append(checks, toolError)
	protocolError := newCheck("sep-2663-tasks-get-status-failed", "TasksProtocolErrorFailedShape", "Protocol error fails with inlined JSON-RPC error", nil)
	failing, err = taskCreate(ctx, client, endpoint, "protocol_error_job", map[string]any{}, 3605)
	failingID, _ = failing["taskId"].(string)
	if err != nil || failingID == "" {
		protocolError.Status, protocolError.ErrorMessage = "FAILURE", "protocol_error_job did not create a task"
	} else {
		terminal, waitErr := taskWaitTerminal(ctx, client, endpoint, failingID)
		errorBody := objectField(terminal, "error")
		_, numericCode := errorBody["code"].(float64)
		_, stringMessage := errorBody["message"].(string)
		if waitErr != nil || terminal["status"] != "failed" || !numericCode || !stringMessage || terminal["result"] != nil {
			protocolError.Status, protocolError.ErrorMessage = "FAILURE", fmt.Sprintf("protocol error task invalid: %v", waitErr)
		}
	}
	checks = append(checks, protocolError)
	cancel := newCheck("sep-2663-cancel-ack-empty-result", "TasksCancelEmptyAck", "Active-task cancellation returns empty complete ack", nil)
	longTask, err := taskCreate(ctx, client, endpoint, "slow_compute", map[string]any{"seconds": 60, "label": "lifecycle-cancel"}, 3606)
	longID, _ := longTask["taskId"].(string)
	if err != nil || longID == "" {
		cancel.Status, cancel.ErrorMessage = "FAILURE", "cancel fixture task not created"
	} else {
		ack, cancelErr := taskCancel(ctx, client, endpoint, longID, 3607)
		if cancelErr != nil || !taskCancelAckValid(ack) {
			cancel.Status, cancel.ErrorMessage = "FAILURE", fmt.Sprintf("cancel ack invalid: %v", cancelErr)
		}
		terminal, waitErr := taskWaitTerminal(ctx, client, endpoint, longID)
		if waitErr != nil {
			cancel.Status, cancel.ErrorMessage = "FAILURE", waitErr.Error()
		}
		cancel.Details = map[string]any{"cancelAck": ack, "statusAfterCancel": terminal["status"]}
	}
	checks = append(checks, cancel)
	idempotent := newCheck("tasks-cancel-terminal-idempotent-ack", "TasksCancelTerminalIdempotentAck", "Terminal-task cancellation returns same empty ack", nil)
	shortTask, err := taskCreate(ctx, client, endpoint, "slow_compute", map[string]any{"seconds": 1, "label": "lifecycle-cancel-terminal"}, 3608)
	shortID, _ := shortTask["taskId"].(string)
	if err != nil || shortID == "" {
		idempotent.Status, idempotent.ErrorMessage = "FAILURE", "terminal cancel fixture task not created"
	} else {
		_, waitErr := taskWaitTerminal(ctx, client, endpoint, shortID)
		ack, cancelErr := taskCancel(ctx, client, endpoint, shortID, 3609)
		if waitErr != nil || cancelErr != nil || !taskCancelAckValid(ack) {
			idempotent.Status, idempotent.ErrorMessage = "FAILURE", fmt.Sprintf("terminal cancel ack invalid: wait=%v cancel=%v", waitErr, cancelErr)
		}
	}
	checks = append(checks, idempotent)
	return checks
}
