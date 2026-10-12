package registry

import (
	"net/http"

	"github.com/mcp-platform/gateway/internal/auth"
)

// setDownstreamHeaders applies the MCP transport headers plus the resolved
// downstream credentials of one route.
//
// Resolution covers both the static header map (whose values may be `secret:`
// references) and the `authentication` block, which is what actually carries a
// downstream bearer token or API key. Before this existed the Gateway published
// credentials from the Manager, the Console let operators save them, and the
// data plane never sent them, so every protected MCP answered 401.
func setDownstreamHeaders(req *http.Request, config RouteConfig) error {
	headers, err := auth.DownstreamHeaders(config.ToRouteServerEntry())
	if err != nil {
		return err
	}
	setRequestHeaders(req, headers)
	return nil
}

func setRequestHeaders(req *http.Request, extra map[string]string) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range extra {
		req.Header.Set(k, v)
	}
}
