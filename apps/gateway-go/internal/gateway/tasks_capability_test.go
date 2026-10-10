package gateway

import (
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/mcptasks"
)

func TestTasksRequireValidCurrentCapabilityDeclaration(t *testing.T) {
	server := &registry.ServerSnapshot{
		Status: registry.StatusConnected,
		Protocol: &contracts.McpProtocolDiagnostics{
			Era: "modern", NegotiatedVersion: mcptasks.SpecVersion,
			Capabilities: mcptasks.ClientCapabilities(),
		},
	}
	if !supportsTaskExtension(server) {
		t.Fatal("valid Tasks V2 server declaration was rejected")
	}
	server.Protocol.Capabilities = map[string]any{"extensions": map[string]any{mcptasks.ExtensionID: nil}}
	if supportsTaskExtension(server) {
		t.Fatal("malformed Tasks settings were advertised")
	}
	server.Protocol.Capabilities = mcptasks.ClientCapabilities()
	server.Protocol.NegotiatedVersion = "2025-11-25"
	if supportsTaskExtension(server) {
		t.Fatal("Tasks V2 was advertised on an older protocol")
	}

	handler := &Handler{}
	params := map[string]any{"_meta": map[string]any{
		mcptasks.ClientCapabilitiesMetaKey: mcptasks.ClientCapabilities(),
	}}
	if !handler.clientAcceptsTasks(params) {
		t.Fatal("valid Tasks request opt-in was rejected")
	}
	params["_meta"].(map[string]any)[mcptasks.ClientCapabilitiesMetaKey] =
		map[string]any{"extensions": map[string]any{mcptasks.ExtensionID: nil}}
	if handler.clientAcceptsTasks(params) {
		t.Fatal("malformed Tasks request opt-in was accepted")
	}
}
