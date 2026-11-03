package server

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestSandboxPolicyIssuerUsesConsoleBoundary(t *testing.T) {
	server, _, _, _ := newTestServer(t, func(options *Options) {
		options.Config.GatewayPublicBaseURL = "http://localhost:8090"
		options.Config.GatewayDownloadSecret = "shared-download-secret"
	})
	body := `{"hostOrigin":"http://localhost:5173","csp":{}}`
	if got := do(t, server, http.MethodPost, "/api/mcp-apps/sandbox", body, nil); got.Code != http.StatusForbidden {
		t.Fatalf("missing Console credential=%d", got.Code)
	}
	headers := map[string]string{consoleTokenHeader: testConsoleToken, "Content-Type": "application/json", "Origin": "http://localhost:5173"}
	response := do(t, server, http.MethodPost, "/api/mcp-apps/sandbox", body, headers)
	var result map[string]string
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil || result["url"] == "" {
		t.Fatalf("issue=%d %s", response.Code, response.Body.String())
	}
	headers["Sec-Fetch-Site"] = "cross-site"
	if got := do(t, server, http.MethodPost, "/api/mcp-apps/sandbox", body, headers); got.Code != http.StatusForbidden {
		t.Fatalf("cross-site signer=%d", got.Code)
	}
}
