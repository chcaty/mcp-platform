package mcpconformance

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestLegacyInteractiveScenariosUseClientCallbacks(t *testing.T) {
	ctx := context.Background()
	server := mcp.NewServer(&mcp.Implementation{Name: "interactive-fixture", Version: "1"},
		&mcp.ServerOptions{SupportedProtocolVersions: []string{"2025-11-25"}})
	server.AddTool(&mcp.Tool{Name: "test_tool_with_logging", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			for i := 0; i < 3; i++ {
				if err := request.Session.Log(ctx, &mcp.LoggingMessageParams{Level: "info", Data: "step"}); err != nil {
					return nil, err
				}
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "done"}}}, nil
		})
	server.AddTool(&mcp.Tool{Name: "test_sampling", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			_, err := request.Session.CreateMessage(ctx, &mcp.CreateMessageParams{MaxTokens: 100,
				Messages: []*mcp.SamplingMessage{{Role: "user", Content: &mcp.TextContent{Text: "test"}}},
			})
			if err != nil {
				return nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "sampled"}}}, nil
		})
	server.AddTool(&mcp.Tool{Name: "test_elicitation", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			_, err := request.Session.Elicit(ctx, &mcp.ElicitParams{
				Message: "information", RequestedSchema: map[string]any{"type": "object", "properties": map[string]any{
					"username": map[string]any{"type": "string"}, "email": map[string]any{"type": "string"},
				}},
			})
			if err != nil {
				return nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "elicited"}}}, nil
		})
	logging := new(loggingCollector)
	samplingRequested, elicitationRequested := new(atomic.Bool), new(atomic.Bool)
	client := mcp.NewClient(&mcp.Implementation{Name: "conformance", Version: "1"}, &mcp.ClientOptions{
		LoggingMessageHandler: logging.receive,
		CreateMessageHandler: func(context.Context, *mcp.CreateMessageRequest) (*mcp.CreateMessageResult, error) {
			samplingRequested.Store(true)
			return &mcp.CreateMessageResult{Role: "assistant", Content: &mcp.TextContent{Text: "test response"}, Model: "test-model"}, nil
		},
		ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			elicitationRequested.Store(true)
			return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"username": "testuser", "email": "test@example.com"}}, nil
		},
	})
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	session, err := client.Connect(ctx, clientTransport, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	for _, check := range []Check{
		runLegacyLoggingOnSession(ctx, session, logging),
		runLegacySamplingOnSession(ctx, session, samplingRequested),
		runLegacyElicitationOnSession(ctx, session, elicitationRequested),
	} {
		if check.Status != "SUCCESS" || len(check.SpecReferences) == 0 {
			t.Errorf("interactive check = %+v", check)
		}
	}
}
