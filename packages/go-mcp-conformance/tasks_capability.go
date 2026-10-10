package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
)

const tasksExtensionID = "io.modelcontextprotocol/tasks"

func tasksMeta(enabled bool) map[string]any {
	caps := map[string]any{}
	if enabled {
		caps["extensions"] = map[string]any{tasksExtensionID: map[string]any{}}
	}
	return map[string]any{"io.modelcontextprotocol/clientCapabilities": caps}
}

// RunTasksCapabilityNegotiation ports the optional SEP-2663 capability checks.
func RunTasksCapabilityNegotiation(ctx context.Context, endpoint string, client *http.Client) []Check {
	const version = "2026-07-28"
	checks := []Check{}
	discovery, err := sendStatelessRPC(ctx, client, endpoint, version, "server/discover", map[string]any{"_meta": tasksMeta(true)}, 3001)
	advertised := newCheck("tasks-extension-advertised", "TasksExtensionAdvertised", "Server advertises the tasks extension in capabilities.extensions", nil)
	if err != nil {
		advertised.Status, advertised.ErrorMessage = "FAILURE", err.Error()
	} else {
		caps := objectField(objectField(discovery.Body, "result"), "capabilities")
		exts := objectField(caps, "extensions")
		if _, legacy := caps["tasks"]; legacy {
			advertised.Status, advertised.ErrorMessage = "FAILURE", "server advertised legacy capabilities.tasks"
		}
		if _, present := exts[tasksExtensionID]; !present {
			advertised.Status, advertised.ErrorMessage = "FAILURE", "tasks extension missing from capabilities.extensions"
		}
	}
	checks = append(checks, advertised)
	methods := newCheck("sep-2663-tasks-methods-non-declaring", "TasksMethodsGatedWithoutExtension", "Task methods reject clients that did not declare the extension", nil)
	for index, probe := range []struct {
		method string
		params map[string]any
	}{
		{"tasks/get", map[string]any{"taskId": "gate-test"}},
		{"tasks/update", map[string]any{"taskId": "gate-test", "inputResponses": map[string]any{}}},
		{"tasks/cancel", map[string]any{"taskId": "gate-test"}},
	} {
		probe.params["_meta"] = tasksMeta(false)
		response, probeErr := sendStatelessRPC(ctx, client, endpoint, version, probe.method, probe.params, 3002+index)
		if probeErr != nil || rpcErrorCode(response.Body) != -32021 {
			methods.Status, methods.ErrorMessage = "FAILURE", fmt.Sprintf("%s: expected -32021, got %d (transport: %v)", probe.method, rpcErrorCode(response.Body), probeErr)
		}
	}
	checks = append(checks, methods)
	syncCall := newCheck("sep-2663-server-rejects-undeclared-client", "TasksToolsCallWithoutExtensionSync", "Undeclared client receives a synchronous ToolResult", nil)
	response, err := sendStatelessRPC(ctx, client, endpoint, version, "tools/call", map[string]any{"name": "slow_compute", "arguments": map[string]any{"seconds": 0, "label": "capability-no-ext"}, "_meta": tasksMeta(false)}, 3005)
	if err != nil {
		syncCall.Status, syncCall.ErrorMessage = "FAILURE", err.Error()
	} else {
		result := objectField(response.Body, "result")
		if result["resultType"] == "task" || result["taskId"] != nil || result["task"] != nil || result["content"] == nil {
			syncCall.Status, syncCall.ErrorMessage = "FAILURE", "expected sync ToolResult without task envelope"
		}
	}
	checks = append(checks, syncCall)
	optIn := newCheck("tasks-per-request-meta-opt-in", "TasksPerRequestMetaOptIn", "Per-request extension declaration permits task creation", nil)
	response, err = sendStatelessRPC(ctx, client, endpoint, version, "tools/call", map[string]any{"name": "slow_compute", "arguments": map[string]any{"seconds": 1, "label": "capability-meta-opt"}, "_meta": tasksMeta(true)}, 3006)
	if err != nil {
		optIn.Status, optIn.ErrorMessage = "FAILURE", err.Error()
	} else {
		result := objectField(response.Body, "result")
		if result["resultType"] != "task" || result["taskId"] == nil || result["task"] != nil {
			optIn.Status, optIn.ErrorMessage = "FAILURE", "expected flat CreateTaskResult with taskId"
		}
		if taskID, ok := result["taskId"].(string); ok && taskID != "" {
			_, _ = sendStatelessRPC(ctx, client, endpoint, version, "tasks/cancel", map[string]any{"taskId": taskID, "_meta": tasksMeta(true)}, 3007)
		}
	}
	checks = append(checks, optIn)
	return checks
}
