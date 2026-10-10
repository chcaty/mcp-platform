package gateway

import (
	"fmt"
	"sort"
	"strings"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/registry"
)

type routeOwners map[string][]registry.ServerSnapshot

func capabilityRoutes(
	servers []registry.ServerSnapshot,
	keys func(registry.ServerSnapshot) []string,
) routeOwners {
	owners := routeOwners{}
	for _, server := range servers {
		seen := map[string]bool{}
		for _, key := range keys(server) {
			if !seen[key] {
				owners[key] = append(owners[key], server)
				seen[key] = true
			}
		}
	}
	return owners
}

func (owners routeOwners) resolve(key, kind string) (*registry.ServerSnapshot, error) {
	matches := owners[key]
	if len(matches) == 0 {
		return nil, nil
	}
	if len(matches) > 1 {
		ids := make([]string, 0, len(matches))
		for _, server := range matches {
			ids = append(ids, server.ID)
		}
		sort.Strings(ids)
		return nil, fmt.Errorf("Ambiguous %s %q in MCP servers %s. Use /mcp/<serverId>; Platform does not rename or guess routes.", kind, key, strings.Join(ids, ", "))
	}
	return &matches[0], nil
}

func (owners routeOwners) validate(kind string) error {
	keys := make([]string, 0, len(owners))
	for key := range owners {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, err := owners.resolve(key, kind); err != nil {
			return err
		}
	}
	return nil
}

func toolRouteKeys(server registry.ServerSnapshot) []string {
	var keys []string
	for _, tool := range server.Tools {
		if tool.Name != platformCurrentUserToolName {
			keys = append(keys, tool.Name)
		}
	}
	return keys
}

func resourceRouteKeys(server registry.ServerSnapshot) []string {
	var keys []string
	for _, resource := range server.Resources {
		keys = append(keys, resource.URI)
	}
	for _, tool := range server.Tools {
		keys = append(keys, contracts.AppResourceURIs(tool.Meta)...)
	}
	return keys
}

func promptRouteKeys(server registry.ServerSnapshot) []string {
	var keys []string
	for _, prompt := range server.Prompts {
		keys = append(keys, prompt.Name)
	}
	return keys
}
