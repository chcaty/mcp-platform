package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
)

// RunTasksRequiredTaskError checks -32021 for a required-task tool called
// without declaring io.modelcontextprotocol/tasks.
func RunTasksRequiredTaskError(ctx context.Context, endpoint string, client *http.Client) []Check {
	response, err := sendStatelessRPC(ctx, client, endpoint, "2026-07-28", "tools/call", map[string]any{
		"name": "failing_job", "arguments": map[string]any{}, "_meta": tasksMeta(false),
	}, 3401)
	codeCheck := newCheck("sep-2663-server-returns-missing-capability-when-required", "TasksRequiredCapabilityError", "Required-task tool returns -32021 for undeclared client", nil)
	if err != nil {
		codeCheck.Status, codeCheck.ErrorMessage = "FAILURE", err.Error()
		return []Check{codeCheck}
	}
	if code := rpcErrorCode(response.Body); code != -32021 {
		codeCheck.Status, codeCheck.ErrorMessage = "FAILURE", fmt.Sprintf("expected -32021, got %d", code)
		return []Check{codeCheck}
	}
	dataCheck := newCheck("sep-2663-server-returns-missing-capability-data-shape", "TasksRequiredCapabilityDataShape", "Error data names the required Tasks extension", nil)
	errorBody := objectField(response.Body, "error")
	data, present := errorBody["data"]
	if !present || data == nil {
		dataCheck.Status, dataCheck.ErrorMessage = "INFO", "error omitted optional data field"
	} else {
		dataObject, ok := data.(map[string]any)
		if !ok {
			dataCheck.Status, dataCheck.ErrorMessage = "FAILURE", "error data is not an object"
			return []Check{codeCheck, dataCheck}
		}
		required := objectField(objectField(dataObject, "requiredCapabilities"), "extensions")
		if _, found := required[tasksExtensionID]; !found {
			dataCheck.Status, dataCheck.ErrorMessage = "FAILURE", "data.requiredCapabilities.extensions does not contain Tasks"
		}
	}
	return []Check{codeCheck, dataCheck}
}
