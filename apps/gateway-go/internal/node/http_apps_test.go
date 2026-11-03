package node

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/mcpapps/sandbox"
)

func TestAppsProxyUsesExistingGatewayHTTPListener(t *testing.T) {
	node := newTestNode(t, func(cfg *config.Config) {
		cfg.DownloadSecret = "shared-secret"
		cfg.PublicBaseURL = "https://gateway.example"
	})
	issuer, err := sandbox.New(sandbox.Options{Keys: []string{"shared-secret"}, PublicBaseURL: "https://gateway.example"})
	if err != nil {
		t.Fatal(err)
	}
	address, err := issuer.IssueURL(sandbox.Policy{HostOrigin: "https://console.example"})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, address, nil)
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	response := httptest.NewRecorder()
	node.handler().ServeHTTP(response, request)
	if response.Code != 200 || !strings.Contains(response.Body.String(), "sandbox-proxy-ready") {
		t.Fatalf("proxy=%d %s", response.Code, response.Body.String())
	}
	response = httptest.NewRecorder()
	node.handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "https://gateway.example"+sandbox.ProxyPath+"?token=invalid", nil))
	if response.Code != 403 {
		t.Fatalf("unsigned proxy=%d", response.Code)
	}
}
