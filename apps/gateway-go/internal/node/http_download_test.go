package node

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/mcp-platform/gateway/internal/config"
)

// TestToolCallExternalizesSameOriginDownloads pins the end-to-end download path:
// a same-origin file link returned by a tool must reach the caller as a signed
// Gateway URL, and a foreign host must be left alone.
//
// The rewrite is response-only on purpose, so the link that gets *learned* stays
// the downstream one: a later resources/read has to address the server, not the
// Gateway's own proxy.
func TestToolCallExternalizesSameOriginDownloads(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(c *config.Config) {
		c.DownloadSecret = "download-secret"
		c.PublicBaseURL = "https://gateway.example.com"
	})
	downstream := newFakeDownstream(t)
	registerServer(t, n, "srv-1", downstream, true)

	// The fake downstream's own URL is the owning origin.
	downstream.setToolResult("echo", map[string]any{
		"content": []any{
			map[string]any{"type": "resource_link", "uri": downstream.srv.URL + "/files/report.csv"},
			map[string]any{"type": "resource_link", "uri": "http://elsewhere.example/secret"},
		},
		"structuredContent": map[string]any{"download_url": downstream.srv.URL + "/files/raw.bin"},
	})

	w := doServe(t, n, http.MethodPost, "/mcp/srv-1",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	result := decodeJSON(t, w)["result"].(map[string]any)
	content := result["content"].([]any)

	first := content[0].(map[string]any)["uri"].(string)
	if !strings.HasPrefix(first, "https://gateway.example.com/mcp/srv-1/_download?") {
		t.Fatalf("same-origin link was not externalized: %q", first)
	}
	parsed, err := url.Parse(first)
	if err != nil {
		t.Fatalf("externalized URL does not parse: %v", err)
	}
	if parsed.Query().Get("signature") == "" || parsed.Query().Get("expires") == "" {
		t.Fatalf("externalized URL is not signed: %q", first)
	}

	// A foreign host is never signed: the proxy would fetch it on our behalf.
	if second := content[1].(map[string]any)["uri"].(string); second != "http://elsewhere.example/secret" {
		t.Fatalf("a foreign host must not be externalized, got %q", second)
	}
	structured := result["structuredContent"].(map[string]any)
	if uri, _ := structured["download_url"].(string); !strings.Contains(uri, "/_download?") {
		t.Fatalf("structuredContent download_url = %q, want a gateway URL", uri)
	}
}

// TestToolCallLeavesDownloadsAloneWithoutASigningKey is the control: with no
// download secret there is nothing to sign, so the result must pass through
// untouched rather than gaining broken links.
func TestToolCallLeavesDownloadsAloneWithoutASigningKey(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	registerServer(t, n, "srv-1", downstream, true)

	uri := downstream.srv.URL + "/files/report.csv"
	downstream.setToolResult("echo", map[string]any{
		"content": []any{map[string]any{"type": "resource_link", "uri": uri}},
	})
	w := doServe(t, n, http.MethodPost, "/mcp/srv-1",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, nil)
	result := decodeJSON(t, w)["result"].(map[string]any)
	content := result["content"].([]any)
	if got := content[0].(map[string]any)["uri"].(string); got != uri {
		t.Fatalf("uri = %q, want it untouched", got)
	}
}
