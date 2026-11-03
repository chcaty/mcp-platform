package gateway

import (
	"context"
	"encoding/json"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/authz"
	"github.com/mcp-platform/mcptasks"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

// Task results retain the producing runtime from the caller-bound signed token,
// including terminal results served after that runtime has disappeared. Never
// infer ownership from the current server or from caller-supplied route fields.
func (h *Handler) rememberTaskLinkedResources(ctx context.Context, user *contracts.UserContext, serverID string, request *jsonrpc.Request, response []byte) {
	if user == nil || request == nil || !h.tasks.enabled() || h.learned == nil {
		return
	}
	if request.Method != mcptasks.MethodGet && request.Method != mcptasks.MethodResultV1 {
		return
	}
	if h.taskRequestScope(request.Method, request.Params, user, serverID) != "" {
		return
	}
	var params struct{ TaskID string }
	if err := json.Unmarshal(request.Params, &params); err != nil {
		return
	}
	route, err := h.tasks.Tokens.Decode(params.TaskID, user)
	if err != nil || route.Kind != "" || route.TargetID == "" || !authz.Allowed(h.grants(), user, route.AuthorizationID, "call") {
		return
	}
	owner := contracts.LearnedResourceOwner{ServerID: route.SourceServerID, PodID: route.PodID, TargetID: route.TargetID}
	if !contracts.IsLearnedResourceOwner(owner) {
		return
	}
	var envelope struct {
		Result map[string]any  `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(response, &envelope); err != nil || len(envelope.Error) > 0 && string(envelope.Error) != "null" || envelope.Result == nil {
		return
	}
	result := envelope.Result
	if request.Method == mcptasks.MethodGet {
		if route.Generation == "v1" || result["status"] != string(mcptasks.StatusCompleted) {
			return
		}
		result, _ = result["result"].(map[string]any)
	} else if route.Generation != "v1" {
		return
	}
	if result == nil || result["isError"] == true {
		return
	}
	h.rememberLinkedResourcesFrom(ctx, user, owner, result, h.resourceScope())
}
