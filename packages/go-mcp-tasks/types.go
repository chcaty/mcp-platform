package mcptasks

import (
	"encoding/json"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Status string

const (
	StatusWorking       Status = "working"
	StatusInputRequired Status = "input_required"
	StatusCompleted     Status = "completed"
	StatusFailed        Status = "failed"
	StatusCancelled     Status = "cancelled"
)

// Valid reports whether the status belongs to the official Tasks vocabulary.
func (s Status) Valid() bool {
	switch s {
	case StatusWorking, StatusInputRequired, StatusCompleted, StatusFailed, StatusCancelled:
		return true
	default:
		return false
	}
}

// Terminal reports whether the task has finished and cannot return to an active state.
func (s Status) Terminal() bool {
	return s == StatusCompleted || s == StatusFailed || s == StatusCancelled
}

func (s Status) Active() bool { return s == StatusWorking || s == StatusInputRequired }

// Task is the common Tasks V2 wire shape. TTLMs is intentionally not omitted:
// the extension requires ttlMs even when its value is null.
type Task struct {
	TaskID         string `json:"taskId"`
	Status         Status `json:"status"`
	StatusMessage  string `json:"statusMessage,omitempty"`
	CreatedAt      string `json:"createdAt"`
	LastUpdatedAt  string `json:"lastUpdatedAt"`
	TTLMs          *int64 `json:"ttlMs"`
	PollIntervalMs *int64 `json:"pollIntervalMs,omitempty"`
}

type CreateTaskResult struct {
	mcp.ResultBase
	ResultType string `json:"resultType"`
	Task
}

// GetTaskResult represents tasks/get. The status-specific fields are maps to
// preserve future server-to-client request and tool-result extensions.
type GetTaskResult struct {
	mcp.ResultBase
	ResultType string `json:"resultType"`
	Task
	InputRequests map[string]any `json:"inputRequests,omitzero"`
	Result        map[string]any `json:"result,omitzero"`
	Error         map[string]any `json:"error,omitzero"`
}

type GetTaskParams struct {
	mcp.ParamsBase
	TaskID string `json:"taskId"`
}

type UpdateTaskParams struct {
	mcp.ParamsBase
	TaskID         string         `json:"taskId"`
	InputResponses map[string]any `json:"inputResponses"`
}

type CancelTaskParams struct {
	mcp.ParamsBase
	TaskID string `json:"taskId"`
}

type Ack struct {
	mcp.ResultBase
	ResultType string `json:"resultType"`
}

func NewAck() Ack { return Ack{ResultType: "complete"} }

// NewCreateTaskResult builds a validated task handle for a server response.
func NewCreateTaskResult(task Task) (CreateTaskResult, error) {
	result := CreateTaskResult{ResultType: "task", Task: task}
	if issues := validateTyped(result, ValidateCreateTaskResult); len(issues) > 0 {
		return CreateTaskResult{}, fmt.Errorf("invalid CreateTaskResult: %s", issues[0].Message)
	}
	return result, nil
}

// NewGetTaskResult builds a status-specific tasks/get response.
func NewGetTaskResult(task Task, inputRequests, result, taskError map[string]any) (GetTaskResult, error) {
	response := GetTaskResult{ResultType: "complete", Task: task,
		InputRequests: inputRequests, Result: result, Error: taskError}
	if issues := validateTyped(response, ValidateGetTaskResult); len(issues) > 0 {
		return GetTaskResult{}, fmt.Errorf("invalid GetTaskResult: %s", issues[0].Message)
	}
	return response, nil
}

func validateTyped(value any, validate func(map[string]any) []Issue) []Issue {
	data, err := json.Marshal(value)
	if err != nil {
		return []Issue{{"json", Error, err.Error()}}
	}
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil {
		return []Issue{{"json", Error, err.Error()}}
	}
	return validate(object)
}
