package gateway

import (
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/mcpmeta"
	"github.com/mcp-platform/gateway/internal/registry"
)

func (h *Handler) handlePromptsList(w http.ResponseWriter, req *jsonRPCRequest, user *contracts.UserContext, requestID, serverID string, started time.Time) {
	if h.publication != nil {
		h.writeResult(w, req.ID, map[string]any{"prompts": []any{}})
		return
	}
	servers := h.visibleServers(user, serverID)
	if err := capabilityRoutes(servers, promptRouteKeys).validate("prompt"); err != nil {
		h.writeError(w, -32602, err.Error(), req.ID)
		h.auditWriteForServer(requestID, user, serverID, "prompt.list", serverID, false, time.Since(started), err.Error())
		return
	}
	prompts := make([]map[string]any, 0)
	for _, s := range servers {
		for _, p := range s.Prompts {
			prompts = append(prompts, downstreamDescriptor(p.Descriptor, p))
		}
	}
	if len(servers) > 1 {
		sort.SliceStable(prompts, func(i, j int) bool {
			left, _ := prompts[i]["name"].(string)
			right, _ := prompts[j]["name"].(string)
			return left < right
		})
	}
	h.writeResult(w, req.ID, map[string]any{"prompts": prompts})
	h.auditWriteForServer(requestID, user, serverID, "prompt.list", serverID, true, time.Since(started), "")
}

func (h *Handler) handlePromptsGet(w http.ResponseWriter, httpReq *http.Request, req *jsonRPCRequest, user *contracts.UserContext, requestID, serverID string, started time.Time) {
	params, _ := req.Params.(map[string]any)
	name, _ := params["name"].(string)

	entry, routeErr := h.findPromptOwner(name, user, serverID)
	if routeErr != nil {
		h.writeError(w, -32602, routeErr.Error(), req.ID)
		h.auditWriteForServer(requestID, user, serverID, "prompt.get", name, false, time.Since(started), routeErr.Error())
		return
	}
	if entry == nil {
		h.writeError(w, -32602, fmt.Sprintf("Unknown prompt: %s", name), req.ID)
		h.auditWriteForServer(requestID, user, serverID, "prompt.get", name, false, time.Since(started), "unknown prompt")
		return
	}

	// Same rule as resources/read: fetching a prompt runs downstream code and
	// therefore requires the `call` grant.
	if !h.authorizeCall(w, req, user, entry.ID, name, "prompt.get", requestID, started) {
		return
	}

	result, err := h.registry.RawRequest(httpReq.Context(), entry.ID, "", "prompts/get", mcpmeta.DownstreamParams(params, user, requestID), req.ID)
	if err != nil {
		h.writeDownstreamError(w, err, req.ID)
		h.auditWriteForServer(requestID, user, entry.ID, "prompt.get", name, false, time.Since(started), err.Error())
		return
	}
	h.writeResult(w, req.ID, result)
	h.auditWriteForServer(requestID, user, entry.ID, "prompt.get", name, true, time.Since(started), "")
}

func (h *Handler) findPromptOwner(name string, user *contracts.UserContext, filterServerID string) (*registry.ServerSnapshot, error) {
	if h.publication != nil {
		return nil, nil
	}
	return capabilityRoutes(h.visibleServers(user, filterServerID), promptRouteKeys).resolve(name, "prompt")
}
