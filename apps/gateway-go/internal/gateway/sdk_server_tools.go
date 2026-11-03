package gateway

import (
	"encoding/json"
	"fmt"

	"github.com/mcp-platform/contracts"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Register only the addressed, visible tool. The SDK needs its schema before
// dispatch to validate Mcp-Param-* headers; execution and raw results still pass
// through the platform middleware. Publication aliases use the source schema.
func (h *Handler) registerSDKToolSchema(server *mcp.Server, request *jsonrpc.Request, user *contracts.UserContext, serverID string) error {
	if request.Method != "tools/call" {
		return nil
	}
	var params struct{ Name string }
	if err := json.Unmarshal(request.Params, &params); err != nil || params.Name == "" {
		return nil // The SDK validates malformed params before business dispatch.
	}
	if params.Name == platformCurrentUserToolName {
		schema, _ := platformCurrentUserTool()["inputSchema"].(map[string]any)
		return addSDKToolSchema(server, params.Name, schema)
	}
	if h.publicationProblem(user) != "" {
		return nil // Preserve the business handler's publication authorization error.
	}
	owner, err := h.findToolOwner(params.Name, user, serverID)
	if err != nil || owner == nil {
		return nil // Unknown, hidden and ambiguous tools stay on the policy path.
	}
	sourceName := params.Name
	if binding := h.publicationBinding(params.Name); binding != nil {
		sourceName = binding.SourceToolName
	}
	for _, tool := range owner.Tools {
		if tool.Name == sourceName {
			return addSDKToolSchema(server, params.Name, tool.InputSchema)
		}
	}
	return nil
}

func addSDKToolSchema(server *mcp.Server, name string, schema map[string]any) (err error) {
	// AddTool treats invalid schemas as programmer errors and panics. Here they
	// come from a downstream peer: reject this call without crashing the request
	// or preventing unrelated tools from being listed or called.
	defer func() {
		if problem := recover(); problem != nil {
			err = fmt.Errorf("invalid schema for tool %q: %v", name, problem)
		}
	}()
	// Tools are executed exclusively by the raw proxy middleware in ServeMCP.
	server.AddTool(&mcp.Tool{Name: name, InputSchema: schema}, nil)
	return nil
}
