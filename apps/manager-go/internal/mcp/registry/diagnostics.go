package registry

import (
	"time"

	"github.com/mcp-platform/contracts"
	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
)

// buildDiagnostics assembles the protocol diagnostics block the Console shows.
func buildDiagnostics(client *mcpclient.Client, capabilities map[string]any, tools, resources, prompts *mcpclient.CacheHint) *contracts.McpProtocolDiagnostics {
	if capabilities == nil {
		capabilities = map[string]any{}
	}
	diagnostics := &contracts.McpProtocolDiagnostics{
		NegotiatedVersion: client.NegotiatedVersion(),
		Era:               client.ProtocolEra(),
		SupportedVersions: client.SupportedVersions(),
		Instructions:      client.Instructions(),
		Capabilities:      capabilities,
		Cache:             map[string]contracts.McpCacheHint{},
		ConnectedAt:       time.Now().UTC().Format(time.RFC3339),
	}
	if info := client.ServerInfo(); info != nil && info.Name != "" {
		diagnostics.ServerInfo = map[string]any{"name": info.Name, "version": info.Version}
		if info.Title != "" {
			diagnostics.ServerInfo["title"] = info.Title
		}
	}
	addCache := func(name string, hint *mcpclient.CacheHint) {
		if hint == nil {
			return
		}
		converted := contracts.McpCacheHint{TTLMs: 0, CacheScope: hint.CacheScope}
		if hint.TTLMs != nil {
			converted.TTLMs = *hint.TTLMs
		}
		if converted.TTLMs == 0 && converted.CacheScope == "" {
			return
		}
		diagnostics.Cache[name] = converted
	}
	addCache("tools", tools)
	addCache("resources", resources)
	addCache("prompts", prompts)
	return diagnostics
}
