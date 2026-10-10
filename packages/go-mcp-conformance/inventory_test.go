package mcpconformance

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestReadOnlyOfficialScenariosAgainstSDKServer(t *testing.T) {
	ctx := context.Background()
	server := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "test_simple_text", Description: "Return text", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{}, nil
		})
	server.AddTool(&mcp.Tool{Name: "test_image_content", Description: "Return image", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{}, nil
		})
	server.AddResource(&mcp.Resource{Name: "Text", URI: "test://static-text"},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{}, nil
		})
	server.AddPrompt(&mcp.Prompt{Name: "test_simple_prompt", Description: "Say hello"},
		func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			return &mcp.GetPromptResult{}, nil
		})
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "conformance", Version: "1"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })
	checks := RunInventory(ctx, clientSession, "2026-07-28")
	if len(checks) != 5 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("%s: %s: %s", check.ID, check.Status, check.ErrorMessage)
		}
		if len(check.SpecReferences) == 0 {
			t.Errorf("%s: missing upstream specReferences", check.ID)
		}
	}
}

func TestOfficialToolNameShouldRuleIsWarning(t *testing.T) {
	check := checkToolNames([]*mcp.Tool{{Name: "invalid/name"}})
	if check.Status != "WARNING" || !strings.Contains(check.ErrorMessage, "outside") {
		t.Fatalf("tool name SHOULD check = %+v", check)
	}
}

func TestToolOrderSmallChangingSetsMatchUpstream(t *testing.T) {
	for _, tc := range []struct {
		name   string
		orders [][]string
		want   string
	}{
		{name: "all small", orders: [][]string{{"a"}, {"b"}, {"a"}}, want: "INFO"},
		{name: "set grows", orders: [][]string{{"a"}, {"a", "b"}, {"a", "b"}}, want: "WARNING"},
		{name: "reordered", orders: [][]string{{"a", "b"}, {"b", "a"}, {"a", "b"}}, want: "WARNING"},
		{name: "stable", orders: [][]string{{"a", "b"}, {"a", "b"}, {"a", "b"}}, want: "SUCCESS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := checkToolOrderSnapshots(tc.orders); got.Status != tc.want {
				t.Fatalf("status = %s, want %s: %+v", got.Status, tc.want, got)
			}
		})
	}
}

func TestFrozenServerCoverageReportsImplementedPort(t *testing.T) {
	for version, expected := range map[string]struct{ required, implemented int }{
		"2025-11-25": {30, 30}, "2026-07-28": {37, 37},
	} {
		coverage, ok := ServerCoverage(version)
		if !ok || coverage.Complete != (expected.required == expected.implemented) || len(coverage.Required) != expected.required || len(coverage.Implemented) != expected.implemented || len(coverage.SafeInManager) != 3 || len(coverage.Missing) != expected.required-expected.implemented {
			t.Fatalf("%s coverage = %+v, found %v", version, coverage, ok)
		}
	}
	if _, ok := ServerCoverage("2025-03-26"); ok {
		t.Fatal("invented an official frozen requirement set for 2025-03-26")
	}
}
