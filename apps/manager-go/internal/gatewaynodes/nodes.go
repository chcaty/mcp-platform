package gatewaynodes

import (
	"net/url"
	"strings"
)

// GatewayNodeInput is one Gateway endpoint to probe.
type GatewayNodeInput struct {
	// ID is the short label for the node; the URL host is used when it is empty.
	ID string `json:"id"`
	// URL is the base URL of the gateway node, e.g. `http://gateway-1:8090`.
	URL string `json:"url"`
}

// ParseGatewayNodesEnv parses the `GATEWAY_NODES` environment variable. It
// accepts a comma-separated list of node URLs, optionally labeled as
// `label=http://host:port`:
//
//	GATEWAY_NODES=gateway-1=http://gateway-1:8090,http://gateway-2:8090
//
// It mirrors `parseGatewayNodesEnv` in the TypeScript and returns an empty slice
// for an unset or blank value.
func ParseGatewayNodesEnv(raw string) []GatewayNodeInput {
	if strings.TrimSpace(raw) == "" {
		return []GatewayNodeInput{}
	}
	parts := strings.Split(raw, ",")
	nodes := make([]GatewayNodeInput, 0, len(parts))
	for _, rawPart := range parts {
		part := strings.TrimSpace(rawPart)
		if part == "" {
			continue
		}
		if equal := strings.Index(part, "="); equal > 0 {
			label := part[:equal]
			if strings.TrimSpace(label) != "" && !strings.Contains(label, "/") {
				nodes = append(nodes, GatewayNodeInput{ID: strings.TrimSpace(label), URL: strings.TrimSpace(part[equal+1:])})
				continue
			}
		}
		nodes = append(nodes, GatewayNodeInput{URL: part})
	}
	return nodes
}

// gatewayUnreachableHosts are loopback/unspecified hosts: they name nothing
// another workload can dial.
var gatewayUnreachableHosts = map[string]struct{}{
	"localhost": {},
	"0.0.0.0":   {},
	"::1":       {},
}

// isGatewayUnreachableHost mirrors `isUnreachableHost`.
func isGatewayUnreachableHost(hostname string) bool {
	host := strings.ToLower(hostname)
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	if _, unreachable := gatewayUnreachableHosts[host]; unreachable {
		return true
	}
	return strings.HasPrefix(host, "127.")
}

// gatewayCallableBaseURL mirrors `callableBaseUrl`: it normalises a configured
// Gateway URL into a copyable base address, or returns "" when the value is
// empty, relative, a non-HTTP scheme, or a loopback host that no other workload
// can reach. A Gateway can sit behind a path prefix, so the prefix is kept; only
// the trailing slash is dropped so the `/mcp` suffix cannot double up.
func gatewayCallableBaseURL(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return ""
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return ""
	}
	if parsed.Hostname() == "" || isGatewayUnreachableHost(parsed.Hostname()) {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host + strings.TrimRight(parsed.EscapedPath(), "/")
}

// GatewayClusterBaseURL returns the base URL of the Gateway as reachable from
// inside the deployment, which the Console turns into the in-cluster call entry
// (`<base>/mcp`) next to the public address. It returns "" when no candidate can
// serve as one.
//
// `GATEWAY_NODES` wins over `internalURL`: the Helm chart renders the former as
// the namespace-qualified Service DNS name
// (`<fullname>-gateway.<namespace>.svc`), which resolves from every namespace,
// while the latter is the bare Service name Manager dials itself and only
// resolves inside its own namespace. Manager's built-in default
// (`http://127.0.0.1:8090`) is never advertised — it names nothing another
// workload can call — so an unconfigured Manager reports no in-cluster entry and
// the Console shows the public address only. Mirrors `gatewayClusterBaseUrl`.
func GatewayClusterBaseURL(nodes []GatewayNodeInput, internalURL string) string {
	for _, node := range nodes {
		if base := gatewayCallableBaseURL(node.URL); base != "" {
			return base
		}
	}
	return gatewayCallableBaseURL(internalURL)
}
