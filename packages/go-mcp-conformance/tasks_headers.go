package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
)

func taskRequestHeaders(ctx context.Context, client *http.Client, endpoint, method string, params map[string]any, id int, headers map[string]string) (rawRPCResult, error) {
	params["_meta"] = map[string]any{
		"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
		"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "conformance-client", "version": "1.0.0"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{"extensions": map[string]any{tasksExtensionID: map[string]any{}}},
	}
	return sendRawRPCWithHeaders(ctx, client, endpoint, "2026-07-28", method, params, id, headers)
}

// RunTasksRequestHeaders ports the optional SEP-2243 Tasks routing checks.
func RunTasksRequestHeaders(ctx context.Context, endpoint string, client *http.Client) []Check {
	checks := []Check{}
	positive := newCheck("tasks-headers-tolerate-mcp-method-on-tools-call", "TasksHeadersTolerateMcpMethodOnToolsCall", "Matched Mcp-Method permits sync tool dispatch", nil)
	response, err := taskRequestHeaders(ctx, client, endpoint, "tools/call", map[string]any{"name": "greet", "arguments": map[string]any{"name": "sep-2243"}}, 3501, map[string]string{"Mcp-Method": "tools/call"})
	if err != nil {
		positive.Status, positive.ErrorMessage = "FAILURE", err.Error()
	} else {
		result := objectField(response.Body, "result")
		content, _ := result["content"].([]any)
		text := ""
		if len(content) > 0 {
			if first, ok := content[0].(map[string]any); ok {
				text, _ = first["text"].(string)
			}
		}
		if result["resultType"] != "complete" || text != "Hello, sep-2243!" {
			positive.Status, positive.ErrorMessage = "FAILURE", "matched routing header altered greet result"
		}
	}
	checks = append(checks, positive)
	created, createErr := taskRequest(ctx, client, endpoint, "tools/call", map[string]any{"name": "slow_compute", "arguments": map[string]any{"seconds": 60, "label": "headers-tasks-get"}}, 3502)
	taskID, _ := objectField(created.Body, "result")["taskId"].(string)
	accepted := newCheck("sep-2663-routing-headers-accepted-on-tasks-get", "TasksRoutingHeadersAcceptedOnGet", "Matched Mcp-Method and Mcp-Name dispatch tasks/get", nil)
	if createErr != nil || taskID == "" {
		accepted.Status, accepted.ErrorMessage = "FAILURE", "slow_compute did not create task"
	} else {
		response, err = taskRequestHeaders(ctx, client, endpoint, "tasks/get", map[string]any{"taskId": taskID}, 3503, map[string]string{"Mcp-Method": "tasks/get", "Mcp-Name": taskID})
		if err != nil || objectField(response.Body, "result")["taskId"] != taskID || objectField(response.Body, "result")["status"] == nil {
			accepted.Status, accepted.ErrorMessage = "FAILURE", fmt.Sprintf("tasks/get failed with matched headers: %v", err)
		}
	}
	checks = append(checks, accepted)
	wrongMethod := newCheck("tasks-headers-reject-mismatched-method", "TasksHeadersRejectMismatchedMethod", "Mismatched Mcp-Method returns HeaderMismatch", nil)
	response, err = taskRequestHeaders(ctx, client, endpoint, "tools/call", map[string]any{"name": "greet", "arguments": map[string]any{"name": "header-mismatch"}}, 3504, map[string]string{"Mcp-Method": "tasks/get"})
	if err != nil || rpcErrorCode(response.Body) != -32020 {
		wrongMethod.Status, wrongMethod.ErrorMessage = "FAILURE", fmt.Sprintf("expected -32020, got %d (transport: %v)", rpcErrorCode(response.Body), err)
	}
	checks = append(checks, wrongMethod)
	wrongName := newCheck("sep-2663-server-rejects-mismatched-mcp-name-on-tasks-get", "TasksHeadersRejectMismatchedName", "Mismatched Mcp-Name on tasks/get returns HeaderMismatch", nil)
	if taskID == "" {
		wrongName.Status, wrongName.ErrorMessage = "FAILURE", "routing task fixture unavailable"
	} else {
		response, err = taskRequestHeaders(ctx, client, endpoint, "tasks/get", map[string]any{"taskId": taskID}, 3505, map[string]string{"Mcp-Name": "sep-2663-wrong-task-id-for-routing-header-mismatch"})
		if err != nil || rpcErrorCode(response.Body) != -32020 {
			wrongName.Status, wrongName.ErrorMessage = "FAILURE", fmt.Sprintf("expected -32020, got %d (transport: %v)", rpcErrorCode(response.Body), err)
		}
		_, _ = taskRequest(ctx, client, endpoint, "tasks/cancel", map[string]any{"taskId": taskID}, 3506)
	}
	checks = append(checks, wrongName)
	return checks
}
