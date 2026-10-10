package mcpapps

import (
	"context"
	"encoding/base64"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestInspectToolMetaKeepsMCPAppsSeparateFromVendorMetadata(t *testing.T) {
	tests := []struct {
		name      string
		meta      map[string]any
		declared  bool
		uri       string
		errorCode string
	}{
		{"nested", map[string]any{"ui": map[string]any{"resourceUri": "ui://weather/view.html?build=1", "visibility": []any{"app"}}}, true, "ui://weather/view.html?build=1", ""},
		{"legacy flat", map[string]any{LegacyResourceURIKey: "ui://weather/view.html"}, true, "ui://weather/view.html", ""},
		{"hostless", map[string]any{"ui": map[string]any{"resourceUri": "ui:///view.html"}}, true, "ui:///view.html", ""},
		{"vendor only", map[string]any{"openai/outputTemplate": "ui://weather/view.html"}, false, "", ""},
		{"bad visibility", map[string]any{"ui": map[string]any{"visibility": []any{"agent"}}}, true, "", "tool-visibility"},
		{"bad URI", map[string]any{"ui": map[string]any{"resourceUri": "https://example.test/view.html"}}, true, "", "tool-uri"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := InspectToolMeta(tt.meta)
			if got.Declared != tt.declared || got.URI != tt.uri {
				t.Fatalf("InspectToolMeta() = %+v", got)
			}
			if tt.errorCode == "" {
				for _, issue := range got.Issues {
					if issue.Severity == Error {
						t.Fatalf("unexpected error: %+v", issue)
					}
				}
				return
			}
			for _, issue := range got.Issues {
				if issue.Code == tt.errorCode && issue.Severity == Error {
					return
				}
			}
			t.Fatalf("missing %s error in %+v", tt.errorCode, got.Issues)
		})
	}
}

func TestValidateReadResultUsesExactURIAndAllowsBlob(t *testing.T) {
	uri := "ui://weather/view.html?build=2"
	valid := map[string]any{"contents": []any{map[string]any{
		"uri": uri, "mimeType": ResourceMIMEType,
		"blob": base64.StdEncoding.EncodeToString([]byte("<!doctype html><html></html>")),
	}}}
	if issues := ValidateReadResult(uri, valid); len(issues) != 0 {
		t.Fatalf("valid blob issues = %+v", issues)
	}
	if issues := ValidateReadResult("ui://weather/view.html?build=1", valid); len(issues) != 1 || issues[0].Code != "read-uri" {
		t.Fatalf("version mismatch issues = %+v", issues)
	}
	badMeta := map[string]any{"contents": []any{map[string]any{
		"uri": uri, "mimeType": ResourceMIMEType, "text": "<html></html>",
		"_meta": map[string]any{"ui": map[string]any{"csp": map[string]any{"connectDomains": []any{42}}}},
	}}}
	if issues := ValidateReadResult(uri, badMeta); len(issues) != 1 || issues[0].Code != "resource-csp-connectDomains" {
		t.Fatalf("invalid CSP issues = %+v", issues)
	}
}

func TestUIClientCapabilitySupportsHTML(t *testing.T) {
	if !SupportsUI(ClientCapabilities()) {
		t.Fatal("generated client capabilities do not advertise MCP Apps HTML")
	}
	if sdk := SDKClientCapabilities(); sdk == nil || sdk.Extensions[ExtensionID] == nil {
		t.Fatal("official Go SDK capabilities do not advertise MCP Apps")
	}
	if SupportsUI(map[string]any{"extensions": map[string]any{ExtensionID: map[string]any{"mimeTypes": []any{"image/png"}}}}) {
		t.Fatal("unrelated MIME type was accepted")
	}
}

func TestServerHelpersRegisterLegacyToolAndHTMLResource(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	server := mcp.NewServer(&mcp.Implementation{Name: "app-server", Version: "1"}, nil)
	uri := "ui://demo/view.html"
	tool := &mcp.Tool{Name: "show", InputSchema: map[string]any{"type": "object"},
		Meta: mcp.Meta{LegacyResourceURIKey: uri}}
	if err := AddTool(server, tool, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	resource := &mcp.Resource{Name: "View", URI: uri}
	if err := AddResource(server, resource, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: ResourceMIMEType, Text: "<!doctype html><html></html>"}}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	go func() { _ = server.Run(ctx, serverTransport) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "app-client", Version: "1"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if negotiated := session.InitializeResult(); negotiated == nil || negotiated.ProtocolVersion != "2026-07-28" {
		t.Fatalf("official Go SDK negotiated %+v; want current core MCP 2026-07-28", negotiated)
	}
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 1 {
		t.Fatalf("ListTools() = %+v, %v", tools, err)
	}
	declaration := InspectToolMeta(tools.Tools[0].Meta)
	if declaration.URI != uri || len(declaration.Issues) != 0 {
		t.Fatalf("registered tool metadata = %+v", declaration)
	}
	ui, _ := tools.Tools[0].Meta["ui"].(map[string]any)
	if ui["resourceUri"] != uri {
		t.Fatalf("legacy tool was not normalized: %+v", tools.Tools[0].Meta)
	}
	resources, err := session.ListResources(ctx, nil)
	if err != nil || len(resources.Resources) != 1 || resources.Resources[0].MIMEType != ResourceMIMEType {
		t.Fatalf("ListResources() = %+v, %v", resources, err)
	}
	if tool.Meta["ui"] != nil || resource.MIMEType != "" {
		t.Fatal("server helpers mutated caller-owned declarations")
	}
}

func TestOfficialSDKConnectsToOlderCoreProtocol(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	server := mcp.NewServer(&mcp.Implementation{Name: "legacy-app-server", Version: "1"},
		&mcp.ServerOptions{SupportedProtocolVersions: []string{"2025-03-26"}})
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	go func() { _ = server.Run(ctx, serverTransport) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "app-client", Version: "1"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if negotiated := session.InitializeResult(); negotiated == nil || negotiated.ProtocolVersion != "2025-03-26" {
		t.Fatalf("legacy negotiation = %+v", negotiated)
	}
}
