package adminapi

import (
	"context"
	"net/url"
	"os"
	"strings"

	"github.com/mcp-platform/manager/internal/gatewaynodes"
)

// apiGatewayInternalURL is the Gateway base URL the Manager dials. It mirrors
// the bootstrap default so the API layer needs no extra configuration.
func apiGatewayInternalURL() string {
	if value := strings.TrimSpace(os.Getenv("GATEWAY_INTERNAL_URL")); value != "" {
		return value
	}
	return "http://127.0.0.1:8090"
}

// apiGatewayNodes reads the configured Gateway data-plane nodes.
func apiGatewayNodes() []gatewaynodes.GatewayNodeInput {
	return gatewaynodes.ParseGatewayNodesEnv(os.Getenv("GATEWAY_NODES"))
}

// apiConfiguredBaseURL normalises a configured public URL the way the
// TypeScript `configuredBaseUrl` does: an empty, relative or non-HTTP value is
// reported as absent rather than published as an unreachable address.
func apiConfiguredBaseURL(configured string) string {
	candidate := strings.TrimSpace(configured)
	if candidate == "" {
		return ""
	}
	parsed, err := url.Parse(candidate)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return ""
	}
	return strings.TrimRight(candidate, "/")
}

// apiGatewayPublicBaseURL is the public Gateway origin shown to the Console.
func apiGatewayPublicBaseURL() string {
	return apiConfiguredBaseURL(os.Getenv("GATEWAY_PUBLIC_BASE_URL"))
}

// apiGatewayClusterURL is the in-cluster Gateway entry shown next to the public
// address. It mirrors the TypeScript, which resolves it from GATEWAY_NODES and
// the *configured* GATEWAY_INTERNAL_URL (never the loopback default).
func apiGatewayClusterURL() string {
	return gatewaynodes.GatewayClusterBaseURL(apiGatewayNodes(), strings.TrimSpace(os.Getenv("GATEWAY_INTERNAL_URL")))
}

// apiGatewayProbeInputs resolves the Gateway nodes the Settings status panel
// probes: live discovery on Kubernetes, then GATEWAY_NODES, then the Gateway
// service endpoint.
func apiGatewayProbeInputs(ctx context.Context) []gatewaynodes.GatewayNodeInput {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("RUNTIME_PROVIDER")), "kubernetes") {
		if discovered := gatewaynodes.DiscoverGatewayNodes(ctx); len(discovered) > 0 {
			return discovered
		}
	}
	if nodes := apiGatewayNodes(); len(nodes) > 0 {
		return nodes
	}
	return []gatewaynodes.GatewayNodeInput{{ID: "gateway", URL: apiGatewayInternalURL()}}
}
