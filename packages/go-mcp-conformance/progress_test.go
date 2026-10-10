package mcpconformance

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestProgressScenarioChecksMatchingOrderedNotifications(t *testing.T) {
	for _, tc := range []struct {
		name, token, want string
		values            []float64
	}{
		{"ordered", progressToken, "SUCCESS", []float64{0, 50, 100}},
		{"wrong token", "other", "FAILURE", []float64{0, 50, 100}},
		{"decreasing", progressToken, "FAILURE", []float64{50, 0, 100}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			server := mcp.NewServer(&mcp.Implementation{Name: "progress-fixture", Version: "1"}, nil)
			server.AddTool(&mcp.Tool{Name: "test_tool_with_progress", InputSchema: map[string]any{"type": "object"}},
				func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
					for _, value := range tc.values {
						if err := request.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{
							ProgressToken: tc.token, Progress: value, Total: 100,
						}); err != nil {
							return nil, err
						}
					}
					return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "done"}}}, nil
				})
			collector := new(progressCollector)
			client := mcp.NewClient(&mcp.Implementation{Name: "conformance", Version: "1"},
				&mcp.ClientOptions{ProgressNotificationHandler: collector.receive})
			clientTransport, serverTransport := mcp.NewInMemoryTransports()
			serverSession, err := server.Connect(ctx, serverTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = serverSession.Close() })
			session, err := client.Connect(ctx, clientTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = session.Close() })
			check := runProgressOnSession(ctx, session, collector)
			if check.Status != tc.want || len(check.SpecReferences) == 0 {
				t.Fatalf("check = %+v", check)
			}
			if tc.name == "decreasing" && !strings.Contains(check.ErrorMessage, "increasing") {
				t.Fatalf("check = %+v", check)
			}
		})
	}
}
