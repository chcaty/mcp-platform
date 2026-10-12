package control

import (
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/mcpclient"
)

// PlatformCurrentUserToolName is the platform-injected tool the Gateway adds to
// every route; it is filtered out of downstream capability views.
const PlatformCurrentUserToolName = "platform_get_current_user"

// ServerStatus is the connection status of one gateway route.
type ServerStatus string

const (
	ServerConnected ServerStatus = "connected"
	ServerError     ServerStatus = "error"
	ServerDisabled  ServerStatus = "disabled"
)

// ServerSnapshot is the Manager's view of one gateway route. It is the
// Manager-side snapshot type the whole control plane passes around.
type ServerSnapshot struct {
	ID                string                            `json:"id"`
	Config            contracts.McpServerConfig         `json:"config"`
	Status            ServerStatus                      `json:"status"`
	Error             string                            `json:"error,omitempty"`
	Tools             []mcpclient.Tool                  `json:"tools"`
	Resources         []mcpclient.Resource              `json:"resources"`
	ResourceTemplates []mcpclient.ResourceTemplate      `json:"resourceTemplates"`
	Prompts           []mcpclient.Prompt                `json:"prompts"`
	Protocol          *contracts.McpProtocolDiagnostics `json:"protocol,omitempty"`
	// GatewayURL is the Manager-facing standard MCP route; never a downstream
	// service URL.
	GatewayURL string `json:"gatewayUrl,omitempty"`
	// GatewayAuthenticationRequired reports whether the Manager authenticates to
	// the Gateway. Retained in the public snapshot contract for existing clients.
	GatewayAuthenticationRequired bool `json:"gatewayAuthenticationRequired,omitempty"`
}

// DownstreamCapabilityTools filters the platform-injected tool out of a
// capability list.
func DownstreamCapabilityTools(tools []mcpclient.Tool) []mcpclient.Tool {
	filtered := make([]mcpclient.Tool, 0, len(tools))
	for _, tool := range tools {
		if tool.Name == PlatformCurrentUserToolName {
			continue
		}
		filtered = append(filtered, tool)
	}
	return filtered
}

// SafeSnapshot redacts credentials before a snapshot is returned by the
// management API. Mirrors safeSnapshot in server-validation.ts.
func SafeSnapshot(snapshot ServerSnapshot) ServerSnapshot {
	redacted := snapshot
	// Copy with make+copy, not append([]T(nil), ...): appending zero elements onto
	// a nil slice returns nil, which encoding/json renders as null. The management
	// API contract declares tools/resources/prompts as required arrays, and the
	// Console dereferences them directly (`.find`, `.filter`, `.length`), so an
	// empty capability list has to stay an empty array. make([]T, 0) is non-nil.
	redacted.Tools = make([]mcpclient.Tool, len(snapshot.Tools))
	copy(redacted.Tools, snapshot.Tools)
	redacted.Resources = make([]mcpclient.Resource, len(snapshot.Resources))
	copy(redacted.Resources, snapshot.Resources)
	redacted.ResourceTemplates = make([]mcpclient.ResourceTemplate, len(snapshot.ResourceTemplates))
	copy(redacted.ResourceTemplates, snapshot.ResourceTemplates)
	redacted.Prompts = make([]mcpclient.Prompt, len(snapshot.Prompts))
	copy(redacted.Prompts, snapshot.Prompts)

	if snapshot.Config.Transport == "stdio" && snapshot.Config.Env != nil {
		env := make(map[string]string, len(snapshot.Config.Env))
		for key := range snapshot.Config.Env {
			env[key] = "***"
		}
		redacted.Config.Env = env
	}
	if snapshot.Config.Transport == "http" && snapshot.Config.Headers != nil {
		headers := make(map[string]string, len(snapshot.Config.Headers))
		for key := range snapshot.Config.Headers {
			headers[key] = "***"
		}
		redacted.Config.Headers = headers
	}
	return redacted
}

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
