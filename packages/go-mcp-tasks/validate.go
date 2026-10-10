package mcptasks

import "github.com/mcp-platform/mcpprotocol/protocolschema"

// ValidateCreateTaskResult checks the 2026-07-28 CreateTaskResult shape.
func ValidateCreateTaskResult(result map[string]any) []Issue {
	issues := validateTask(result)
	if result["resultType"] != "task" {
		issues = append(issues, Issue{"result-type", Error, "CreateTaskResult.resultType must be task"})
	}
	return withSchemaIssues(issues, "CreateTaskResultV2Schema", result)
}

// ValidateGetTaskResult checks the status-specific payload required by tasks/get.
func ValidateGetTaskResult(result map[string]any) []Issue {
	issues := validateDetailedTask(result)
	if result["resultType"] != "complete" {
		issues = append(issues, Issue{"result-type", Error, "tasks/get resultType must be complete"})
	}
	return withSchemaIssues(issues, "GetTaskResultV2Schema", result)
}

// ValidateTaskNotification checks a notifications/tasks payload. Notifications
// carry a detailed task without the resultType field used in task responses.
func ValidateTaskNotification(params map[string]any) []Issue {
	return withSchemaIssues(validateDetailedTask(params), "TaskStatusNotificationParamsV2Schema", params)
}

func validateDetailedTask(result map[string]any) []Issue {
	issues := validateTask(result)
	switch result["status"] {
	case "input_required":
		if _, ok := result["inputRequests"].(map[string]any); !ok {
			issues = append(issues, Issue{"input-requests", Error, "input_required task needs inputRequests object"})
		}
	case "completed":
		if _, ok := result["result"].(map[string]any); !ok {
			issues = append(issues, Issue{"result", Error, "completed task needs result object"})
		}
	case "failed":
		if taskError, ok := result["error"].(map[string]any); !ok {
			issues = append(issues, Issue{"error", Error, "failed task needs JSON-RPC error object"})
		} else if !safeInteger(taskError["code"]) {
			issues = append(issues, Issue{"error-code", Error, "failed task error.code must be an integer"})
		} else if _, ok := taskError["message"].(string); !ok {
			issues = append(issues, Issue{"error-message", Error, "failed task error.message must be a string"})
		}
	}
	return issues
}

// ValidateTaskRequest checks the required fields of the three Tasks methods.
func ValidateTaskRequest(method string, params map[string]any) []Issue {
	if method != MethodGet && method != MethodUpdate && method != MethodCancel {
		return []Issue{{"method", Error, "unknown Tasks method"}}
	}
	var issues []Issue
	if _, ok := params["taskId"].(string); !ok {
		issues = append(issues, Issue{"task-id", Error, "taskId must be a string"})
	}
	if method == MethodUpdate {
		if _, ok := params["inputResponses"].(map[string]any); !ok {
			issues = append(issues, Issue{"input-responses", Error, "tasks/update requires inputResponses object"})
		}
	}
	name := map[string]string{MethodGet: "GetTaskRequestV2Schema", MethodUpdate: "UpdateTaskRequestV2Schema", MethodCancel: "CancelTaskRequestV2Schema"}[method]
	return withSchemaIssues(issues, name, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
}

// ValidateAck checks the empty acknowledgement from tasks/update or cancel.
func ValidateAck(result map[string]any) []Issue {
	if result["resultType"] != "complete" {
		return []Issue{{"result-type", Error, "Tasks acknowledgement resultType must be complete"}}
	}
	return withSchemaIssues(nil, "UpdateTaskResultV2Schema", result)
}

func validateTask(task map[string]any) []Issue {
	if task == nil {
		return []Issue{{"task", Error, "task result must be an object"}}
	}
	var issues []Issue
	if _, ok := task["taskId"].(string); !ok {
		issues = append(issues, Issue{"task-id", Error, "taskId must be a string"})
	}
	if status, ok := task["status"].(string); !ok || !Status(status).Valid() {
		issues = append(issues, Issue{"status", Error, "task status is not in the Tasks V2 vocabulary"})
	}
	for _, field := range []string{"createdAt", "lastUpdatedAt"} {
		if _, ok := task[field].(string); !ok {
			issues = append(issues, Issue{"timestamp", Error, field + " must be a string"})
		}
	}
	if value, present := task["ttlMs"]; !present {
		issues = append(issues, Issue{"ttl", Error, "ttlMs is required (integer or null)"})
	} else if value != nil && !safeInteger(value) {
		issues = append(issues, Issue{"ttl", Error, "ttlMs must be a JSON safe integer or null"})
	}
	if value, present := task["pollIntervalMs"]; present && !safeInteger(value) {
		issues = append(issues, Issue{"poll-interval", Error, "pollIntervalMs must be a JSON safe integer"})
	}
	if value, present := task["statusMessage"]; present {
		if _, ok := value.(string); !ok {
			issues = append(issues, Issue{"status-message", Error, "statusMessage must be a string"})
		}
	}
	return issues
}

func safeInteger(value any) bool {
	_, ok := protocolschema.SafeInteger(value)
	return ok
}

func withSchemaIssues(issues []Issue, name string, value any) []Issue {
	if len(issues) != 0 {
		return issues
	}
	if err := ValidateWire("v2", name, value); err != nil {
		return []Issue{{"schema", Error, err.Error()}}
	}
	return nil
}
