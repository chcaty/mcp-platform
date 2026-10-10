package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRunnerOverStreamableHTTPReportsPartialCoverage(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "test_simple_text", Description: "A test tool", InputSchema: map[string]any{"type": "object"}}, nil)
	server.AddResource(&mcp.Resource{Name: "fixture", URI: "test://fixture"}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: "test://fixture", Text: "fixture"}}}, nil
	})
	server.AddPrompt(&mcp.Prompt{Name: "fixture", Description: "A test prompt"}, nil)
	endpoint := httptest.NewServer(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true},
	))
	defer endpoint.Close()
	var out, errOut bytes.Buffer
	code := run([]string{"-url", endpoint.URL}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q, stdout %q", code, errOut.String(), out.String())
	}
	var result report
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.ProtocolVersion != "2026-07-28" || result.Coverage == nil ||
		len(result.Coverage.Required) != 37 || len(result.Coverage.Implemented) != 37 ||
		len(result.Checks) != 40 || !result.Coverage.Complete || result.ClientCoverage == nil ||
		len(result.ClientCoverage.Required) != 32 || len(result.ClientCoverage.Implemented) != 32 || !result.ClientCoverage.Complete {
		t.Fatalf("report = %+v", result)
	}
}
