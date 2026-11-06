package node

import (
	"net/http"
	"strings"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/registry"
)

// mcpTarget contains one resolved destination. Publication requests carry the
// pinned publication definition; direct and host-routed requests carry a server.
type mcpTarget struct {
	serverID      string
	publicationID string
	publication   contracts.RouteToolPublication
}

func (n *Node) resolveMCPTarget(w http.ResponseWriter, r *http.Request) (mcpTarget, bool) {
	path := r.URL.Path
	var target mcpTarget
	if path == "/mcp/publish" || strings.HasPrefix(path, "/mcp/publish/") {
		target.publicationID = extractPublicationID(path)
		publication, ok := n.getPublications()[target.publicationID]
		if target.publicationID == "" || !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Tool publication not found"})
			return mcpTarget{}, false
		}
		for _, binding := range publication.Tools {
			snap := n.reg.Get(binding.SourceServerID)
			if snap == nil || snap.Status != registry.StatusConnected {
				w.Header().Set("Retry-After", "1")
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Tool publication is not ready"})
				return mcpTarget{}, false
			}
		}
		target.publication = publication
		return target, true
	}

	target.serverID = extractServerID(path)
	if target.serverID == "" {
		target.serverID = n.cfg.HostRoutes[strings.ToLower(r.Host)]
	}
	if target.serverID == "" {
		return target, true
	}
	snap := n.reg.Get(target.serverID)
	if snap == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "MCP service not found"})
		return mcpTarget{}, false
	}
	if snap.Status != registry.StatusConnected {
		w.Header().Set("Retry-After", "1")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "MCP service is not ready"})
		return mcpTarget{}, false
	}
	return target, true
}
