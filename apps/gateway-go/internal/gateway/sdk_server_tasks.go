package gateway

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/mcp-platform/mcptasks"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

// The SDK still dispatches a legacy tools/call.task hint through its V1 Tasks
// handler. V2 removes that hint: ignore it before the SDK chooses a handler.
func ignoreLegacyTaskHint(request *jsonrpc.Request, version string) (bool, error) {
	if version < mcptasks.SpecVersion || request.Method != "tools/call" {
		return false, nil
	}
	var params map[string]json.RawMessage
	if err := json.Unmarshal(request.Params, &params); err != nil {
		return false, nil // Leave malformed params to the SDK's validation.
	}
	if _, present := params["task"]; !present {
		return false, nil
	}
	delete(params, "task")
	var err error
	request.Params, err = json.Marshal(params)
	return true, err
}

// The SDK validates routing headers for core methods, but custom Tasks methods
// need the extension's taskId-to-Mcp-Name binding checked by the platform.
func taskNameHeaderProblem(r *http.Request, request *jsonrpc.Request) string {
	if r.Header.Get("Mcp-Protocol-Version") < mcptasks.SpecVersion ||
		(request.Method != mcptasks.MethodGet && request.Method != mcptasks.MethodUpdate && request.Method != mcptasks.MethodCancel) {
		return ""
	}
	var params struct {
		TaskID string `json:"taskId"`
	}
	if err := json.Unmarshal(request.Params, &params); err != nil || params.TaskID == "" {
		return "" // Params validation owns missing or malformed task IDs.
	}
	name := strings.Trim(r.Header.Get("Mcp-Name"), " \t")
	if name == "" {
		return "missing required Mcp-Name header for Tasks method"
	}
	if name != params.TaskID {
		return "Mcp-Name header does not match params.taskId"
	}
	return ""
}

// Method availability and negotiation precede token lookup and endpoint scope:
// an arbitrary taskId cannot turn an undeclared extension into InvalidParams.
func (h *Handler) taskRequestPolicy(method string, params json.RawMessage, version string) error {
	if version < mcptasks.SpecVersion {
		return nil
	}
	if method == mcptasks.MethodResultV1 || method == mcptasks.MethodListV1 {
		return &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "Tasks V1 method is not available in Tasks V2"}
	}
	if !h.tasks.enabled() || (method != mcptasks.MethodGet && method != mcptasks.MethodUpdate && method != mcptasks.MethodCancel) {
		return nil
	}
	var object map[string]any
	if err := json.Unmarshal(params, &object); err != nil {
		return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "Invalid Tasks params"}
	}
	return mcptasks.RequireClientCapability(object)
}
