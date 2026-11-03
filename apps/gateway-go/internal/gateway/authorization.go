package gateway

import (
	"fmt"
	"net/http"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/authz"
	"github.com/mcp-platform/gateway/internal/registry"
)

// authorizeCall enforces the `call` grant for the server about to be executed
// and records the denial. It answers the request itself when it refuses, so a
// caller can simply return.
func (h *Handler) authorizeCall(w http.ResponseWriter, req *jsonRPCRequest, user *contracts.UserContext, serverID, target, action, requestID string, started time.Time) bool {
	if h.publication != nil {
		serverID = h.publicationGrant()
	}
	if authz.Allowed(h.grants(), user, serverID, "call") {
		return true
	}
	h.writeError(w, -32602, fmt.Sprintf("Not authorized to call %s", serverID), req.ID)
	h.auditWriteForServer(requestID, user, serverID, action, target, false, time.Since(started), "not authorized")
	return false
}

// --- helpers ---

func (h *Handler) visibleServers(user *contracts.UserContext, filterServerID string) []registry.ServerSnapshot {
	all := h.registry.List()
	grants := h.grants()
	var result []registry.ServerSnapshot
	for _, snap := range all {
		if snap.Status != registry.StatusConnected {
			continue
		}
		if h.publication != nil {
			for _, binding := range h.publication.document.Tools {
				if binding.SourceServerID == snap.ID {
					result = append(result, snap)
					break
				}
			}
			continue
		}
		if !snap.Config.Expose {
			continue
		}
		if filterServerID != "" && snap.ID != filterServerID {
			continue
		}
		if !authz.Allowed(grants, user, snap.ID, "discover") {
			continue
		}
		result = append(result, snap)
	}
	return result
}

func (h *Handler) findToolOwner(toolName string, user *contracts.UserContext, filterServerID string) (*registry.ServerSnapshot, error) {
	if h.publication != nil {
		if binding := h.publicationBinding(toolName); binding != nil {
			return h.registry.Get(binding.SourceServerID), nil
		}
		return nil, nil
	}
	return capabilityRoutes(h.visibleServers(user, filterServerID), toolRouteKeys).resolve(toolName, "tool")
}
