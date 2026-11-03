package node

import (
	"net/http"
	"testing"

	"github.com/mcp-platform/gateway/internal/config"
)

func TestMCPRejectsCrossOriginBrowserCalls(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(c *config.Config) {
		c.AuthMode = "none"
		c.DevAuth = false
		c.Production = true
	})
	downstream := newFakeDownstream(t)
	registerServer(t, n, "srv-1", downstream, true)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`
	for _, tc := range []struct {
		name, origin, site string
		want               int
	}{
		{"native client", "", "", http.StatusOK},
		{"same origin", "http://example.com", "", http.StatusOK},
		{"foreign origin", "https://attacker.example", "", http.StatusForbidden},
		{"cross-site fetch", "", "cross-site", http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(downstream.seenMethod("tools/call"))
			headers := http.Header{}
			if tc.origin != "" {
				headers.Set("Origin", tc.origin)
			}
			if tc.site != "" {
				headers.Set("Sec-Fetch-Site", tc.site)
			}
			response := doServe(t, n, http.MethodPost, "/mcp/srv-1", body, headers)
			if response.Code != tc.want {
				t.Fatalf("status=%d want=%d body=%s", response.Code, tc.want, response.Body.String())
			}
			if tc.want == http.StatusForbidden && len(downstream.seenMethod("tools/call")) != before {
				t.Fatal("cross-origin request executed a downstream tool")
			}
		})
	}
}
