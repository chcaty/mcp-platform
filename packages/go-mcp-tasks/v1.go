package mcptasks

import (
	"encoding/json"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	ProtocolVersionV1    = "2025-11-25"
	MethodListV1         = "tasks/list"
	MethodResultV1       = "tasks/result"
	NotificationMethodV1 = "notifications/tasks/status"
)

type TaskSupport string

const (
	TaskSupportForbidden TaskSupport = "forbidden"
	TaskSupportOptional  TaskSupport = "optional"
	TaskSupportRequired  TaskSupport = "required"
)

// TaskV1 retains the legacy field names. Do not rewrite ttl to ttlMs on a V1
// connection: task creation, cancellation, and result retrieval also differ.
type TaskV1 struct {
	TaskID        string `json:"taskId"`
	Status        Status `json:"status"`
	StatusMessage string `json:"statusMessage,omitempty"`
	CreatedAt     string `json:"createdAt"`
	LastUpdatedAt string `json:"lastUpdatedAt"`
	TTL           *int64 `json:"ttl"`
	PollInterval  *int64 `json:"pollInterval,omitempty"`
}

type TaskMetadataV1 struct {
	TTL *int64 `json:"ttl,omitempty"`
}

type CreateTaskResultV1 struct {
	mcp.ResultBase
	Task TaskV1 `json:"task"`
}

type GetTaskResultV1 struct {
	mcp.ResultBase
	TaskV1
}

type CancelTaskResultV1 = GetTaskResultV1

type ListTasksParamsV1 struct {
	mcp.ParamsBase
	Cursor *string `json:"cursor,omitempty"`
}

type ListTasksResultV1 struct {
	mcp.ResultBase
	Tasks      []TaskV1 `json:"tasks"`
	NextCursor string   `json:"nextCursor,omitempty"`
}

type ToolExecutionV1 struct {
	TaskSupport TaskSupport `json:"taskSupport,omitempty"`
}

type TaskToolCallCapabilitiesV1 struct {
	Call map[string]any `json:"call,omitzero"`
}
type TaskRequestCapabilitiesV1 struct {
	Tools *TaskToolCallCapabilitiesV1 `json:"tools,omitempty"`
}
type ServerTaskCapabilitiesV1 struct {
	List     map[string]any             `json:"list,omitzero"`
	Cancel   map[string]any             `json:"cancel,omitzero"`
	Requests *TaskRequestCapabilitiesV1 `json:"requests,omitempty"`
}

func HasTaskListCapabilityV1(capabilities ServerTaskCapabilitiesV1) bool {
	return capabilities.List != nil
}
func HasTaskCancelCapabilityV1(capabilities ServerTaskCapabilitiesV1) bool {
	return capabilities.Cancel != nil
}
func HasTaskToolCallCapabilityV1(capabilities ServerTaskCapabilitiesV1) bool {
	return capabilities.Requests != nil && capabilities.Requests.Tools != nil && capabilities.Requests.Tools.Call != nil
}

func IsTaskEligibleMethod(method string) bool { return method == "tools/call" }

func ShouldCallToolAsTaskV1(capabilities ServerTaskCapabilitiesV1, execution ToolExecutionV1, preferTask bool) bool {
	return HasTaskToolCallCapabilityV1(capabilities) &&
		(execution.TaskSupport == TaskSupportRequired || execution.TaskSupport == TaskSupportOptional && preferTask)
}

type CallToolAsTaskParamsV1 struct {
	mcp.ParamsBase
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments,omitzero"`
	Task      TaskMetadataV1 `json:"task"`
}

func CallToolAsTaskV1(name string, arguments map[string]any) CallToolAsTaskParamsV1 {
	return CallToolAsTaskParamsV1{Name: name, Arguments: arguments}
}

// ReadServerTaskCapabilitiesV1 validates the legacy declaration and preserves
// explicit empty capability objects. An absent declaration is an error.
func ReadServerTaskCapabilitiesV1(capabilities map[string]any) (ServerTaskCapabilitiesV1, error) {
	var result ServerTaskCapabilitiesV1
	tasks, exists := capabilities["tasks"]
	if !exists {
		return result, fmt.Errorf("Tasks V1 capability is not declared")
	}
	if err := ValidateWire("v1", "ServerTaskCapabilitiesV1Schema", tasks); err != nil {
		return result, err
	}
	data, err := json.Marshal(tasks)
	if err != nil {
		return result, err
	}
	err = json.Unmarshal(data, &result)
	return result, err
}

// ValidateTaskRequestV1 validates a complete legacy JSON-RPC request.
func ValidateTaskRequestV1(method string, params any) error {
	name := map[string]string{
		MethodGet: "GetTaskRequestV1Schema", MethodResultV1: "GetTaskResultRequestV1Schema",
		MethodCancel: "CancelTaskRequestV1Schema", MethodListV1: "ListTasksRequestV1Schema",
	}[method]
	if name == "" {
		return fmt.Errorf("unsupported Tasks V1 method: %s", method)
	}
	return ValidateWire("v1", name, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
}
