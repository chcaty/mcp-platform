package node

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/mcp-platform/gateway/internal/config"
)

func TestOAuthMetadataAndBearerScope(t *testing.T) {
	h := newJWKSHarness(t)
	n := newTestNode(t, func(c *config.Config) {
		h.configure(c)
		c.OAuthResourceURL = "https://gateway.test/mcp"
		c.OAuthScopes = []string{"mcp:access"}
	})
	downstream := newFakeDownstream(t)
	registerServer(t, n, "srv-1", downstream, true)
	w := doServe(t, n, "GET", "/.well-known/oauth-protected-resource/mcp", "", nil)
	var metadata map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &metadata); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || metadata["resource"] != "https://gateway.test/mcp" {
		t.Fatalf("metadata: %d %s", w.Code, w.Body.String())
	}
	for _, test := range []struct {
		name, token string
		want        int
	}{
		{"missing", "", 401},
		{"scope absent", h.token(t, nil), 403},
		{"valid", h.token(t, map[string]any{"scope": "mcp:access other"}), 200},
		{"bad audience", h.token(t, map[string]any{"scope": "mcp:access", "aud": "wrong"}), 401},
	} {
		t.Run(test.name, func(t *testing.T) {
			header := http.Header{}
			if test.token != "" {
				header.Set("Authorization", "Bearer "+test.token)
			}
			w := doServe(t, n, "POST", "/mcp/srv-1", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, header)
			if w.Code != test.want {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			if test.want != 200 && !strings.Contains(w.Header().Get("WWW-Authenticate"), `resource_metadata="https://gateway.test/.well-known/oauth-protected-resource/mcp"`) {
				t.Fatal("missing discovery challenge")
			}
		})
	}
}
