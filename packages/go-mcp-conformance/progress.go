package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const progressToken = "progress-test-1"

type progressCollector struct {
	mu      sync.Mutex
	updates []mcp.ProgressNotificationParams
}

func (c *progressCollector) receive(_ context.Context, request *mcp.ProgressNotificationClientRequest) {
	if request == nil || request.Params == nil || request.Params.ProgressToken != progressToken {
		return
	}
	c.mu.Lock()
	c.updates = append(c.updates, *request.Params)
	c.mu.Unlock()
}

func (c *progressCollector) snapshot() []mcp.ProgressNotificationParams {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]mcp.ProgressNotificationParams(nil), c.updates...)
}

// RunProgress ports the official tool progress notification scenario. It uses a
// fresh connection so notifications are collected from before the tool call.
func RunProgress(ctx context.Context, endpoint, version string, httpClient *http.Client) Check {
	const id, name, description = "tools-call-with-progress", "ToolsCallWithProgress", "Tool reports progress notifications"
	collector := new(progressCollector)
	client := mcp.NewClient(&mcp.Implementation{Name: "mcp-conformance-go", Version: "0.1.0"},
		&mcp.ClientOptions{ProgressNotificationHandler: collector.receive})
	transport := &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: httpClient, DisableStandaloneSSE: true}
	session, err := client.Connect(ctx, transport, &mcp.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	defer session.Close()
	return runProgressOnSession(ctx, session, collector)
}

func runProgressOnSession(ctx context.Context, session *mcp.ClientSession, collector *progressCollector) Check {
	const id, name, description = "tools-call-with-progress", "ToolsCallWithProgress", "Tool reports progress notifications"
	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "test_tool_with_progress", Arguments: map[string]any{},
		Meta: mcp.Meta{"progressToken": progressToken},
	})
	if err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	// The official scenario reads notifications after the tool completes. Give
	// asynchronous dispatch a short bounded grace period before snapshotting.
	deadline := time.NewTimer(200 * time.Millisecond)
	defer deadline.Stop()
	select {
	case <-ctx.Done():
	case <-deadline.C:
	}
	updates := collector.snapshot()
	var problems []string
	if len(updates) == 0 {
		problems = append(problems, "No progress notifications received")
	} else if len(updates) < 3 {
		problems = append(problems, fmt.Sprintf("Expected at least 3 progress notifications, got %d", len(updates)))
	}
	if len(updates) >= 3 && !(updates[0].Progress <= updates[1].Progress && updates[1].Progress <= updates[2].Progress) {
		problems = append(problems, "Progress values should be increasing")
	}
	check := newCheck(id, name, description, problems)
	check.Details = map[string]any{"progressCount": len(updates), "progressNotifications": updates, "result": result}
	return check
}
