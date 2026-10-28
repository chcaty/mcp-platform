package registry

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestModernProtocolHeadersUseAnnotatedArgumentsOnly(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	params := map[string]any{
		"name": "lookup",
		"arguments": map[string]any{
			"secret": "keep-in-body",
			"region": "日本",
			"nested": map[string]any{"count": float64(42)},
		},
	}
	schema := map[string]any{"properties": map[string]any{
		"region": map[string]any{"type": "string", "x-mcp-header": "Region"},
		"nested": map[string]any{"type": "object", "properties": map[string]any{
			"count": map[string]any{"type": "integer", "x-mcp-header": "Count"},
		}},
	}}
	setProtocolHeaders(req, "tools/call", params, modernProtocolVersion, "", schema)
	if got := req.Header.Get("Mcp-Name"); got != "lookup" {
		t.Fatalf("tool Mcp-Name=%q", got)
	}
	if got := req.Header.Get("Mcp-Param-Region"); got != "=?base64?5pel5pys?=" {
		t.Fatalf("region header=%q", got)
	}
	if got := req.Header.Get("Mcp-Param-Count"); got != "42" {
		t.Fatalf("count header=%q", got)
	}
	if got := req.Header.Get("Mcp-Param-secret"); got != "" {
		t.Fatalf("unannotated argument leaked in header: %q", got)
	}
	read := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	setProtocolHeaders(read, "resources/read", map[string]any{"uri": "res://docs/42"}, modernProtocolVersion, "", nil)
	if got := read.Header.Get("Mcp-Name"); got != "res://docs/42" {
		t.Fatalf("resource Mcp-Name=%q", got)
	}
	legacy := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	setProtocolHeaders(legacy, "tools/call", params, legacyProtocolVersion, "", schema)
	if got := legacy.Header.Get("Mcp-Param-Region"); got != "" {
		t.Fatalf("legacy parameter header=%q", got)
	}
}

func TestRawModernToolCallUsesDiscoveredHeaderSchema(t *testing.T) {
	fake := newFakeMCP(t)
	fake.setLists([]map[string]any{{
		"name": "lookup",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
			"region": map[string]any{"type": "string", "x-mcp-header": "Region"},
			"secret": map[string]any{"type": "string"},
		}},
	}}, nil, nil)
	fake.setRPCOverride(func(method string, _ any, _ map[string]any) (any, *jsonRPCError, string) {
		if method == "server/discover" {
			return map[string]any{
				"resultType": "complete", "supportedVersions": []string{modernProtocolVersion},
				"capabilities": map[string]any{"tools": map[string]any{}},
			}, nil, ""
		}
		return nil, nil, ""
	})
	registry := New()
	t.Cleanup(registry.CloseAll)
	if err := registry.Reload(t.Context(), "modern", RouteConfig{URL: fake.srv.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	_, err := registry.RawRequest(t.Context(), "modern", "", "tools/call", map[string]any{
		"name": "lookup", "arguments": map[string]any{"region": "日本", "secret": "private"},
	}, 7)
	if err != nil {
		t.Fatal(err)
	}
	calls := fake.requestsFor("tools/call")
	if len(calls) != 1 || calls[0].Headers.Get("Mcp-Name") != "lookup" ||
		calls[0].Headers.Get("Mcp-Param-Region") != "=?base64?5pel5pys?=" ||
		calls[0].Headers.Get("Mcp-Param-secret") != "" {
		t.Fatalf("modern call headers = %#v", calls)
	}
}
