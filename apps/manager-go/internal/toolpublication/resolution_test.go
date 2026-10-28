package toolpublication

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
)

func TestPublicationPreservesWireDescriptorAndHashesBeforeAlias(t *testing.T) {
	t.Parallel()
	raw := []byte(`{"name":"render","title":null,"description":"","inputSchema":{"type":"object"},"annotations":{},"icons":[{"src":"https://example.test/icon.svg"}],"x-extension":{"mode":"custom"},"_meta":{"ui":{"resourceUri":"ui://report/view"}}}`)
	var tool mcpclient.Tool
	var original map[string]any
	if err := json.Unmarshal(raw, &tool); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &original); err != nil {
		t.Fatal(err)
	}
	bindings, err := ResolveBindings(contracts.ToolPublication{
		Draft: []contracts.ToolPublicationDraftBinding{{
			ExposedName: "export", SourceServerID: "reports", SourceToolName: "render",
		}},
	}, fixtureLookup(connectedSnapshot("reports", tool)))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(contracts.CanonicalJSON(original)))
	if bindings[0].DescriptorSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("source descriptor hash changed: %s", bindings[0].DescriptorSHA256)
	}
	original["name"] = "export"
	if !reflect.DeepEqual(bindings[0].Descriptor, original) {
		t.Fatalf("aliased descriptor lost wire fields: %#v", bindings[0].Descriptor)
	}
}

// 2. ResolveBindings resolves a draft against a fake ServerLookup
// and computes a stable DescriptorSHA256.
func TestResolveBindingsHashesSourceDescriptor(t *testing.T) {
	sourceTool := mcpclient.Tool{
		Name:        "render",
		Description: "Render a report",
		InputSchema: map[string]any{"type": "object"},
	}
	lookup := fixtureLookup(connectedSnapshot("excel", sourceTool))
	publication := contracts.ToolPublication{
		ID: "report-tools",
		Draft: []contracts.ToolPublicationDraftBinding{{
			ExposedName:    "export_excel",
			SourceServerID: "excel",
			SourceToolName: "render",
			Title:          "Export Excel",
			Description:    "Export the report",
		}},
	}

	bindings, err := ResolveBindings(publication, lookup)
	if err != nil {
		t.Fatalf("ResolveBindings() error = %v", err)
	}
	if len(bindings) != 1 {
		t.Fatalf("ResolveBindings() = %d bindings, want 1", len(bindings))
	}
	binding := bindings[0]
	if binding.ExposedName != "export_excel" || binding.SourceServerID != "excel" || binding.SourceToolName != "render" {
		t.Fatalf("binding = %+v, want the draft identity", binding)
	}
	if binding.Title != "Export Excel" || binding.Description != "Export the report" {
		t.Fatalf("binding overrides = %q/%q, want the draft overrides", binding.Title, binding.Description)
	}

	descriptor, ok := binding.Descriptor.(map[string]any)
	if !ok {
		t.Fatalf("Descriptor = %T, want a JSON object", binding.Descriptor)
	}
	if descriptor["name"] != "export_excel" {
		t.Fatalf("descriptor name = %v, want the exposed name", descriptor["name"])
	}
	if descriptor["title"] != "Export Excel" || descriptor["description"] != "Export the report" {
		t.Fatalf("descriptor overrides = %v/%v, want the draft overrides", descriptor["title"], descriptor["description"])
	}
	if _, ok := descriptor["inputSchema"]; !ok {
		t.Fatalf("descriptor = %+v, want the source inputSchema", descriptor)
	}

	// The hash covers the untouched SOURCE descriptor, which is what the
	// Gateway compares against the downstream tool (gateway.ts).
	sum := sha256.Sum256([]byte(contracts.CanonicalJSON(sourceTool)))
	want := hex.EncodeToString(sum[:])
	if binding.DescriptorSHA256 != want {
		t.Fatalf("DescriptorSHA256 = %q, want %q", binding.DescriptorSHA256, want)
	}

	// Stable across repeated resolutions and independent of the presentation
	// overrides.
	overridden := publication
	overridden.Draft = append([]contracts.ToolPublicationDraftBinding(nil), publication.Draft...)
	overridden.Draft[0].Title = "Different title"
	overridden.Draft[0].Description = ""
	again, err := ResolveBindings(overridden, lookup)
	if err != nil {
		t.Fatalf("ResolveBindings() second call error = %v", err)
	}
	if again[0].DescriptorSHA256 != binding.DescriptorSHA256 {
		t.Fatalf("DescriptorSHA256 changed with presentation overrides: %q vs %q",
			again[0].DescriptorSHA256, binding.DescriptorSHA256)
	}

	if _, err := ResolveBindings(contracts.ToolPublication{ID: "empty"}, lookup); err == nil {
		t.Fatal("ResolveBindings() with an empty draft error = nil, want an error")
	} else if !strings.Contains(err.Error(), "A publication must select at least one tool") {
		t.Fatalf("empty draft error = %q, want the exact TS message", err)
	}
}

// 3. An unknown source server or tool is rejected with an error.
func TestResolveBindingsRejectsUnknownSource(t *testing.T) {
	lookup := fixtureLookup(connectedSnapshot("excel", mcpclient.Tool{Name: "render"}))
	unknownServer := contracts.ToolPublication{ID: "p", Draft: []contracts.ToolPublicationDraftBinding{{
		ExposedName: "export_excel", SourceServerID: "ghost", SourceToolName: "render",
	}}}
	if _, err := ResolveBindings(unknownServer, lookup); err == nil {
		t.Fatal("unknown server error = nil, want an error")
	} else if !strings.Contains(err.Error(), "Source MCP server is not connected: ghost") {
		t.Fatalf("unknown server error = %q, want the exact TS message", err)
	}

	unknownTool := contracts.ToolPublication{ID: "p", Draft: []contracts.ToolPublicationDraftBinding{{
		ExposedName: "export_excel", SourceServerID: "excel", SourceToolName: "missing",
	}}}
	if _, err := ResolveBindings(unknownTool, lookup); err == nil {
		t.Fatal("unknown tool error = nil, want an error")
	} else if !strings.Contains(err.Error(), "Unknown source tool: excel/missing") {
		t.Fatalf("unknown tool error = %q, want the exact TS message", err)
	}

	disconnected := fixtureLookup(SourceSnapshot{ID: "excel"})
	if _, err := ResolveBindings(unknownServer, disconnected); err == nil {
		t.Fatal("disconnected server error = nil, want an error")
	}
}
