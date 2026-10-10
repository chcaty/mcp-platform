package contracts

import "github.com/mcp-platform/mcpprotocol"

// ExtensionDeclarationIssue is retained for platform callers.
//
// Deprecated: use mcpprotocol.ExtensionDeclarationIssue for MCP declarations.
type ExtensionDeclarationIssue = mcpprotocol.ExtensionDeclarationIssue

// InspectExtensionDeclarations delegates common MCP checks to the protocol module.
//
// Deprecated: use mcpprotocol.InspectExtensionDeclarations.
func InspectExtensionDeclarations(capabilities map[string]any) []ExtensionDeclarationIssue {
	return mcpprotocol.InspectExtensionDeclarations(capabilities)
}
