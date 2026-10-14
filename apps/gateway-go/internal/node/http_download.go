package node

import (
	"fmt"
	"net/http"

	"github.com/mcp-platform/gateway/internal/auth"
	"github.com/mcp-platform/gateway/internal/registry"
)

// serveDownload resolves a signed download against the pinned route generation.
func (n *Node) serveDownload(w http.ResponseWriter, r *http.Request, downloadMatch string) {
	n.downloadProxy.ServeDownload(w, r, downloadMatch, func(serverID string) (string, map[string]string, error) {
		snap := n.reg.Get(serverID)
		if snap == nil || snap.Status != registry.StatusConnected || !snap.Config.Expose {
			return "", nil, fmt.Errorf("server %s unavailable", serverID)
		}
		origin := snap.Config.URL
		if origin == "" && len(snap.Pods) > 0 {
			for _, pod := range snap.Pods {
				if pod.Status != "error" {
					origin = pod.URL
					break
				}
			}
		}
		headers, err := auth.DownstreamHeaders(snap.Config.ToRouteServerEntry())
		if err != nil {
			// An unresolvable credential must fail the download rather than
			// fetch it without the authentication the route declares.
			return "", nil, err
		}
		return origin, headers, nil
	})
}
