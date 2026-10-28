package source

import (
	"fmt"
	"strings"

	"github.com/mcp-platform/contracts"
)

// ResolveEndpoints applies the manifest endpoint defaults (id and displayName)
// and returns nil for single-endpoint manifests. The endpoint id defaults to
// `<mcpId>-<pathSlug>` and the display name to `<displayName> (<path>)`.
func ResolveEndpoints(mcpID, displayName string, runtime contracts.McpRuntimeSpec) []contracts.McpEndpoint {
	if len(runtime.Endpoints) < 2 {
		return nil
	}
	endpoints := make([]contracts.McpEndpoint, 0, len(runtime.Endpoints))
	for _, declared := range runtime.Endpoints {
		endpoints = append(endpoints, resolvedEndpoint(mcpID, displayName, declared))
	}
	return endpoints
}

// resolvedEndpoint applies the default id and display name to one declaration.
func resolvedEndpoint(mcpID, displayName string, declared contracts.McpEndpointSpec) contracts.McpEndpoint {
	endpointID := declared.ID
	if endpointID == "" {
		endpointID = mcpID + "-" + pathSlug(declared.Path)
	}
	name := declared.DisplayName
	if name == "" {
		name = fmt.Sprintf("%s (%s)", displayName, declared.Path)
	}
	return contracts.McpEndpoint{ID: endpointID, DisplayName: name, Path: declared.Path}
}

// pathSlug turns an endpoint path into the suffix used by the default endpoint
// server id: `/mcp1` -> `mcp1`, `/order/api/v1` -> `order-api-v1`. The result
// only contains `[a-zA-Z0-9_-]`, so it always satisfies the MCP id pattern.
func pathSlug(endpointPath string) string {
	segments := make([]string, 0, 4)
	for _, segment := range strings.Split(endpointPath, "/") {
		if segment == "" {
			continue
		}
		segments = append(segments, pathSlugPattern.ReplaceAllString(segment, "-"))
	}
	slug := strings.Trim(strings.Join(segments, "-"), "-")
	if slug == "" {
		return "endpoint"
	}
	return slug
}

// validateEndpoints reports the first endpoint id conflict, or "" when every
// declared endpoint can be registered.
func (s *checkoutScanner) validateEndpoints(subdir, mcpID string, declared []contracts.McpEndpointSpec) string {
	reserved := map[string]bool{mcpID: true}
	for _, item := range declared {
		endpointID := item.ID
		if endpointID == "" {
			endpointID = mcpID + "-" + pathSlug(item.Path)
		}
		if !mcpIDPattern.MatchString(endpointID) {
			return fmt.Sprintf("mcp.yaml endpoint %s: server id %q does not match %s", item.Path, endpointID, IDPattern)
		}
		if reserved[endpointID] || s.seenIDs[endpointID] {
			if previous, exists := s.idDirectories[endpointID]; exists {
				s.recordFailure(previous, fmt.Sprintf("endpoint server id %q is also claimed by %s", endpointID, subdir), true)
			}
			return fmt.Sprintf("mcp.yaml endpoint %s: server id %q is already used", item.Path, endpointID)
		}
		reserved[endpointID] = true
	}
	return ""
}
