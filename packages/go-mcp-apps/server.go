package mcpapps

import (
	"fmt"
	"maps"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// SDKClientCapabilities advertises HTML Apps on an official Go SDK client.
func SDKClientCapabilities() *mcp.ClientCapabilities {
	return &mcp.ClientCapabilities{Extensions: map[string]any{
		ExtensionID: map[string]any{"mimeTypes": []string{ResourceMIMEType}},
	}}
}

// AddTool registers an App tool on the official Go MCP SDK. Like the official
// ext-apps server helper, it mirrors the nested resource URI into the legacy
// flat key (and vice versa) for compatibility.
func AddTool(server *mcp.Server, tool *mcp.Tool, handler mcp.ToolHandler) error {
	if server == nil || tool == nil || handler == nil {
		return fmt.Errorf("mcpapps: server, tool and handler are required")
	}
	if tool.Meta == nil {
		return fmt.Errorf("mcpapps: tool metadata is required")
	}
	normalized := *tool
	normalized.Meta = NormalizeToolMeta(tool.Meta)
	server.AddTool(&normalized, handler)
	return nil
}

// AddResource registers a UI resource on the official Go MCP SDK, defaulting
// the listed MIME type as the official ext-apps server helper does.
func AddResource(server *mcp.Server, resource *mcp.Resource, handler mcp.ResourceHandler) error {
	if server == nil || resource == nil || handler == nil {
		return fmt.Errorf("mcpapps: server, resource and handler are required")
	}
	normalized := *resource
	if normalized.MIMEType == "" {
		normalized.MIMEType = ResourceMIMEType
	}
	server.AddResource(&normalized, handler)
	return nil
}

// NormalizeToolMeta mirrors registerAppTool. Empty strings count as absent;
// conflicting nonempty URIs are preserved. Registration does not run schema
// or URI validation; call InspectToolMeta or ValidateWire to diagnose data.
func NormalizeToolMeta(meta map[string]any) map[string]any {
	normalized := maps.Clone(meta)
	if normalized == nil {
		normalized = map[string]any{}
	}
	ui, _ := meta["ui"].(map[string]any)
	nested, _ := ui["resourceUri"].(string)
	legacy, _ := meta[LegacyResourceURIKey].(string)
	if nested != "" && legacy == "" {
		normalized[LegacyResourceURIKey] = nested
	} else if legacy != "" && nested == "" {
		copied := maps.Clone(ui)
		if copied == nil {
			copied = map[string]any{}
		}
		copied["resourceUri"] = legacy
		normalized["ui"] = copied
	}
	return normalized
}
