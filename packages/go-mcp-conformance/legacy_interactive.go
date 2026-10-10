package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func connectLegacyInteractive(ctx context.Context, endpoint, version string, httpClient *http.Client, options *mcp.ClientOptions) (*mcp.ClientSession, error) {
	client := mcp.NewClient(&mcp.Implementation{Name: "mcp-conformance-go", Version: "0.1.0"}, options)
	return client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: httpClient},
		&mcp.ClientSessionOptions{ProtocolVersion: version})
}

type loggingCollector struct {
	mu   sync.Mutex
	logs []*mcp.LoggingMessageParams
}

func (c *loggingCollector) receive(_ context.Context, request *mcp.LoggingMessageRequest) {
	if request == nil || request.Params == nil {
		return
	}
	c.mu.Lock()
	c.logs = append(c.logs, request.Params)
	c.mu.Unlock()
}

func (c *loggingCollector) snapshot() []*mcp.LoggingMessageParams {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]*mcp.LoggingMessageParams(nil), c.logs...)
}

// RunLegacyLogging ports the official 2025-11-25 tool logging scenario.
func RunLegacyLogging(ctx context.Context, endpoint, version string, httpClient *http.Client) Check {
	const id, name, description = "tools-call-with-logging", "ToolsCallWithLogging", "Tool sends log messages during execution"
	collector := new(loggingCollector)
	session, err := connectLegacyInteractive(ctx, endpoint, version, httpClient,
		&mcp.ClientOptions{LoggingMessageHandler: collector.receive})
	if err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	defer session.Close()
	return runLegacyLoggingOnSession(ctx, session, collector)
}

func runLegacyLoggingOnSession(ctx context.Context, session *mcp.ClientSession, collector *loggingCollector) Check {
	const id, name, description = "tools-call-with-logging", "ToolsCallWithLogging", "Tool sends log messages during execution"
	if err := session.SetLoggingLevel(ctx, &mcp.SetLoggingLevelParams{Level: mcp.LoggingLevel("debug")}); err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	if _, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "test_tool_with_logging", Arguments: map[string]any{}}); err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	deadline := time.NewTimer(200 * time.Millisecond)
	defer deadline.Stop()
	select {
	case <-ctx.Done():
	case <-deadline.C:
	}
	logs := collector.snapshot()
	var problems []string
	if len(logs) == 0 {
		problems = append(problems, "No log notifications received")
	} else if len(logs) < 3 {
		problems = append(problems, fmt.Sprintf("Expected at least 3 log messages, got %d", len(logs)))
	}
	check := newCheck(id, name, description, problems)
	check.Details = map[string]any{"logCount": len(logs), "logs": logs}
	return check
}

// RunLegacySampling ports the official client callback exercised by the
// test_sampling fixture tool.
func RunLegacySampling(ctx context.Context, endpoint, version string, httpClient *http.Client) Check {
	const id, name, description = "tools-call-sampling", "ToolsCallSampling", "Tool requests LLM sampling from client"
	requested := new(atomic.Bool)
	session, err := connectLegacyInteractive(ctx, endpoint, version, httpClient, &mcp.ClientOptions{
		CreateMessageHandler: func(context.Context, *mcp.CreateMessageRequest) (*mcp.CreateMessageResult, error) {
			requested.Store(true)
			return &mcp.CreateMessageResult{
				Role: "assistant", Content: &mcp.TextContent{Text: "This is a test response from the client"},
				Model: "test-model", StopReason: "endTurn",
			}, nil
		},
	})
	if err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	defer session.Close()
	return runLegacySamplingOnSession(ctx, session, requested)
}

func runLegacySamplingOnSession(ctx context.Context, session *mcp.ClientSession, requested *atomic.Bool) Check {
	const id, name, description = "tools-call-sampling", "ToolsCallSampling", "Tool requests LLM sampling from client"
	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "test_sampling", Arguments: map[string]any{"prompt": "Test prompt for sampling"},
	})
	if err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	var problems []string
	if !requested.Load() {
		problems = append(problems, "Server did not request sampling from client")
	}
	if result == nil || len(result.Content) == 0 {
		problems = append(problems, "Tool did not return content")
	}
	check := newCheck(id, name, description, problems)
	check.Details = map[string]any{"samplingRequested": requested.Load(), "result": result}
	return check
}

// RunLegacyElicitation ports the official client callback exercised by the
// test_elicitation fixture tool.
func RunLegacyElicitation(ctx context.Context, endpoint, version string, httpClient *http.Client) Check {
	const id, name, description = "tools-call-elicitation", "ToolsCallElicitation", "Tool requests user input from client"
	requested := new(atomic.Bool)
	session, err := connectLegacyInteractive(ctx, endpoint, version, httpClient, &mcp.ClientOptions{
		ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			requested.Store(true)
			return &mcp.ElicitResult{Action: "accept", Content: map[string]any{
				"username": "testuser", "email": "test@example.com",
			}}, nil
		},
	})
	if err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	defer session.Close()
	return runLegacyElicitationOnSession(ctx, session, requested)
}

func runLegacyElicitationOnSession(ctx context.Context, session *mcp.ClientSession, requested *atomic.Bool) Check {
	const id, name, description = "tools-call-elicitation", "ToolsCallElicitation", "Tool requests user input from client"
	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "test_elicitation", Arguments: map[string]any{"message": "Please provide your information"},
	})
	if err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	var problems []string
	if !requested.Load() {
		problems = append(problems, "Server did not request elicitation from client")
	}
	if result == nil || len(result.Content) == 0 {
		problems = append(problems, "Tool did not return content")
	}
	check := newCheck(id, name, description, problems)
	check.Details = map[string]any{"elicitationRequested": requested.Load(), "result": result}
	return check
}
