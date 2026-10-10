// Package mcpapps provides Go server helpers and wire checks for the stable
// 2026-01-26 MCP Apps extension. MCP transport remains with the official Go
// MCP SDK. Browser AppBridge behavior is outside this package.
package mcpapps

import (
	"fmt"
	"net/url"
	"strings"
)

const (
	SpecVersion          = "2026-01-26"
	ExtensionID          = "io.modelcontextprotocol/ui"
	ResourceMIMEType     = "text/html;profile=mcp-app"
	LegacyResourceURIKey = "ui/resourceUri"
)

type Severity string

const (
	Error   Severity = "error"
	Warning Severity = "warning"
)

type Issue struct {
	Code     string
	Severity Severity
	Message  string
}

type ToolDeclaration struct {
	Declared   bool
	URI        string
	Visibility []string
	Issues     []Issue
}

// InspectToolMeta reads only MCP Apps metadata. Vendor-specific UI fields are
// intentionally not interpreted as this extension.
func InspectToolMeta(meta map[string]any) ToolDeclaration {
	var result ToolDeclaration
	if meta == nil {
		return result
	}
	rawUI, hasUI := meta["ui"]
	rawLegacy, hasLegacy := meta[LegacyResourceURIKey]
	if !hasUI && !hasLegacy {
		return result
	}
	result.Declared = true
	result.Visibility = []string{"model", "app"}
	ui := map[string]any{}
	if hasUI {
		var ok bool
		ui, ok = rawUI.(map[string]any)
		if !ok {
			result.Issues = append(result.Issues, Issue{"tool-ui", Error, "_meta.ui must be an object"})
			return result
		}
		if _, misplaced := ui["csp"]; misplaced {
			result.Issues = append(result.Issues, Issue{"tool-csp", Error, "CSP belongs on the UI resource, not the tool"})
		}
		if _, misplaced := ui["permissions"]; misplaced {
			result.Issues = append(result.Issues, Issue{"tool-permissions", Error, "permissions belong on the UI resource, not the tool"})
		}
		if rawVisibility, found := ui["visibility"]; found {
			values, ok := stringArray(rawVisibility)
			if !ok {
				result.Issues = append(result.Issues, Issue{"tool-visibility", Error, "_meta.ui.visibility must be an array of model/app values"})
			} else {
				result.Visibility = values
				for _, value := range values {
					if value != "model" && value != "app" {
						result.Issues = append(result.Issues, Issue{"tool-visibility", Error, "_meta.ui.visibility accepts only model or app"})
						break
					}
				}
			}
		}
		if rawURI, found := ui["resourceUri"]; found {
			uri, ok := rawURI.(string)
			if !ok || !ValidResourceURI(uri) {
				result.Issues = append(result.Issues, Issue{"tool-uri", Error, "_meta.ui.resourceUri must be a valid ui:// URI"})
			} else {
				result.URI = uri
			}
		}
	}
	if hasLegacy {
		uri, ok := rawLegacy.(string)
		if !ok || !ValidResourceURI(uri) {
			result.Issues = append(result.Issues, Issue{"tool-legacy-uri", Error, "_meta[\"ui/resourceUri\"] must be a valid ui:// URI"})
		} else if result.URI == "" {
			result.URI = uri
		} else if result.URI != uri {
			result.Issues = append(result.Issues, Issue{"tool-uri-conflict", Warning, "nested and legacy UI resource URIs differ; nested URI takes precedence"})
		}
	}
	return result
}

// ValidResourceURI follows the extension's ui:// scheme rule. A hostname is
// not required by the spec; ui:///path is a valid absolute UI URI.
func ValidResourceURI(uri string) bool {
	if !strings.HasPrefix(uri, "ui://") || len(uri) <= len("ui://") {
		return false
	}
	parsed, err := url.Parse(uri)
	return err == nil && parsed.Scheme == "ui"
}

// ClientCapabilities is suitable for the MCP initialize capability object.
func ClientCapabilities() map[string]any {
	return map[string]any{"extensions": map[string]any{
		ExtensionID: map[string]any{"mimeTypes": []string{ResourceMIMEType}},
	}}
}

// SupportsUI checks the MIME types offered by a client during initialization.
func SupportsUI(capabilities map[string]any) bool {
	extensions, _ := capabilities["extensions"].(map[string]any)
	ui, _ := extensions[ExtensionID].(map[string]any)
	mimeTypes, ok := stringArray(ui["mimeTypes"])
	if !ok {
		return false
	}
	for _, mimeType := range mimeTypes {
		if mimeType == ResourceMIMEType {
			return true
		}
	}
	return false
}

// ServerCapability is the extension value placed under capabilities.extensions.
func ServerCapability() map[string]any { return map[string]any{} }

func stringArray(value any) ([]string, bool) {
	switch items := value.(type) {
	case []string:
		return items, true
	case []any:
		out := make([]string, 0, len(items))
		for _, item := range items {
			value, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, value)
		}
		return out, true
	default:
		return nil, false
	}
}

func validateResourceMeta(content map[string]any) []Issue {
	meta, found := content["_meta"]
	if !found {
		return nil
	}
	metaMap, ok := meta.(map[string]any)
	if !ok {
		return []Issue{{"resource-meta", Error, "resource _meta must be an object"}}
	}
	rawUI, found := metaMap["ui"]
	if !found {
		return nil
	}
	ui, ok := rawUI.(map[string]any)
	if !ok {
		return []Issue{{"resource-ui", Error, "resource _meta.ui must be an object"}}
	}
	var issues []Issue
	for _, field := range []string{"domain"} {
		if value, found := ui[field]; found {
			if _, ok := value.(string); !ok {
				issues = append(issues, Issue{"resource-" + field, Error, fmt.Sprintf("resource _meta.ui.%s must be a string", field)})
			}
		}
	}
	if value, found := ui["prefersBorder"]; found {
		if _, ok := value.(bool); !ok {
			issues = append(issues, Issue{"resource-border", Error, "resource _meta.ui.prefersBorder must be boolean"})
		}
	}
	if value, found := ui["csp"]; found {
		csp, ok := value.(map[string]any)
		if !ok {
			issues = append(issues, Issue{"resource-csp", Error, "resource _meta.ui.csp must be an object"})
		} else {
			for _, field := range []string{"connectDomains", "resourceDomains", "frameDomains", "baseUriDomains"} {
				if value, found := csp[field]; found {
					if _, ok := stringArray(value); !ok {
						issues = append(issues, Issue{"resource-csp-" + field, Error, fmt.Sprintf("resource _meta.ui.csp.%s must be a string array", field)})
					}
				}
			}
		}
	}
	if value, found := ui["permissions"]; found {
		permissions, ok := value.(map[string]any)
		if !ok {
			issues = append(issues, Issue{"resource-permissions", Error, "resource _meta.ui.permissions must be an object"})
		} else {
			for _, field := range []string{"camera", "microphone", "geolocation", "clipboardWrite"} {
				if value, found := permissions[field]; found {
					if _, ok := value.(map[string]any); !ok {
						issues = append(issues, Issue{"resource-permission-" + field, Error, fmt.Sprintf("resource _meta.ui.permissions.%s must be an object", field)})
					}
				}
			}
		}
	}
	return issues
}
