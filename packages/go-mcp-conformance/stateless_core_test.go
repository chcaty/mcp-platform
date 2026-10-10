package mcpconformance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestStatelessCoreAgainstGoSDKServer(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "fixture", InputSchema: map[string]any{"type": "object"}}, nil)
	server.AddPrompt(&mcp.Prompt{Name: "fixture"}, nil)
	endpoint := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true}))
	defer endpoint.Close()
	checks := RunStatelessCore(context.Background(), endpoint.URL, "2026-07-28", endpoint.Client())
	if len(checks) != 14 {
		t.Fatalf("check count = %d: %+v", len(checks), checks)
	}
	for _, check := range checks {
		if check.ID == "sep-2575-request-meta-invalid-missing-meta" && check.Status != "SUCCESS" {
			t.Errorf("missing meta check = %+v", check)
		}
		if check.ID == "sep-2575-server-implements-discover" && check.Status != "SUCCESS" {
			t.Errorf("discover check = %+v", check)
		}
	}
	methodChecks := RunStatelessRemovedMethods(context.Background(), endpoint.URL, "2026-07-28", endpoint.Client())
	if len(methodChecks) != 7 {
		t.Fatalf("method checks = %+v", methodChecks)
	}
	for _, check := range methodChecks {
		if check.Status != "SUCCESS" {
			t.Errorf("method check = %+v", check)
		}
	}
}
