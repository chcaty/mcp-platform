package mcpconformance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func ssePollingCheck(id, name, description, status, message string) Check {
	check := newCheck(id, name, description, nil)
	check.Status, check.ErrorMessage = status, message
	check.SpecReferences = []SpecReference{{ID: "SEP-1699", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/issues/1699"}}
	return check
}

type pollingSSE struct {
	lastID                                                  string
	hasID, hasPriming, primingFirst, hasRetry, toolResponse bool
	retry, eventCount                                       int
}

func inspectPollingSSE(ctx context.Context, body io.Reader, stats *pollingSSE) error {
	return readSSE(ctx, body, func(event sseEvent) bool {
		if event.ID != nil {
			stats.hasID = true
			stats.lastID = *event.ID
		}
		if event.Retry != nil {
			stats.hasRetry = true
			stats.retry = *event.Retry
		}
		if !event.HasData {
			return true
		}
		stats.eventCount++
		if (event.Data == "" || strings.TrimSpace(event.Data) == "{}") && event.ID != nil && *event.ID != "" {
			stats.hasPriming = true
			if stats.eventCount == 1 {
				stats.primingFirst = true
			}
		}
		var message map[string]any
		if json.Unmarshal([]byte(event.Data), &message) == nil && message["id"] == float64(1) && message["result"] != nil {
			stats.toolResponse = true
			return false
		}
		return true
	})
}

// RunSSEPolling ports the pending SEP-1699 server polling scenario. Its
// test_reconnection diagnostic tool is optional in normal MCP servers.
func RunSSEPolling(ctx context.Context, endpoint, version string, client *http.Client) []Check {
	if client == nil {
		client = http.DefaultClient
	}
	if version >= "2026-07-28" {
		return []Check{ssePollingCheck("server-sse-polling-skipped", "ServerSSEPollingSkipped", "Polling scenario applies to stateful MCP", "SKIPPED", "stateless protocol")}
	}
	checks := []Check{}
	sessionID, negotiated, err := openLegacySSESession(ctx, client, endpoint, version)
	if err != nil {
		return []Check{ssePollingCheck("server-sse-polling-error", "ServerSSEPollingTest", "Test server SSE polling behavior", "FAILURE", err.Error())}
	}
	version = negotiated
	if sessionID == "" {
		checks = append(checks, ssePollingCheck("server-sse-polling-session", "ServerSSEPollingSession", "Server provides session ID for SSE polling tests", "WARNING", "server did not issue a session ID"))
	} else {
		defer terminateRawSession(ctx, client, endpoint, version, sessionID)
	}
	postCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(postCtx, http.MethodPost, endpoint, bytes.NewReader([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"test_reconnection","arguments":{}}}`)))
	if err != nil {
		return append(checks, ssePollingCheck("server-sse-polling-error", "ServerSSEPollingTest", "Test server SSE polling behavior", "FAILURE", err.Error()))
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "text/event-stream, application/json")
	request.Header.Set("Mcp-Protocol-Version", version)
	if sessionID != "" {
		request.Header.Set("Mcp-Session-Id", sessionID)
	}
	response, err := client.Do(request)
	if err != nil {
		return append(checks, ssePollingCheck("server-sse-polling-error", "ServerSSEPollingTest", "Test server SSE polling behavior", "FAILURE", err.Error()))
	}
	defer response.Body.Close()
	if response.StatusCode == 400 || response.StatusCode == 404 {
		return append(checks, ssePollingCheck("server-sse-test-reconnection-tool", "ServerTestReconnectionTool", "Server implements test_reconnection tool", "WARNING", fmt.Sprintf("HTTP %d", response.StatusCode)))
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return append(checks, ssePollingCheck("server-sse-post-request", "ServerSSEPostRequest", "Server accepts POST SSE stream", "FAILURE", fmt.Sprintf("HTTP %d", response.StatusCode)))
	}
	if !strings.Contains(response.Header.Get("Content-Type"), "text/event-stream") {
		return append(checks, ssePollingCheck("server-sse-content-type", "ServerSSEContentType", "Server returns text/event-stream", "INFO", "server returned JSON instead of SSE"))
	}
	stats := &pollingSSE{}
	if err := inspectPollingSSE(postCtx, response.Body, stats); err != nil {
		return append(checks, ssePollingCheck("server-sse-polling-error", "ServerSSEPollingTest", "Read server SSE polling stream", "FAILURE", err.Error()))
	}
	priming := ssePollingCheck("server-sse-priming-event", "ServerSendsPrimingEvent", "Server SHOULD send an initial empty SSE event with ID", "SUCCESS", "")
	if !stats.hasPriming || !stats.primingFirst {
		priming.Status, priming.ErrorMessage = "WARNING", "priming event missing or not first"
	}
	priming.Details = map[string]any{"hasPrimingEvent": stats.hasPriming, "primingEventIsFirst": stats.primingFirst, "hasEventId": stats.hasID, "lastEventId": stats.lastID, "eventCount": stats.eventCount}
	checks = append(checks, priming)
	retry := ssePollingCheck("server-sse-retry-field", "ServerSendsRetryField", "Server SHOULD send SSE retry field", "SUCCESS", "")
	if !stats.hasRetry {
		retry.Status, retry.ErrorMessage = "WARNING", "retry field missing"
	}
	retry.Details = map[string]any{"hasRetryField": stats.hasRetry, "retryValue": stats.retry}
	checks = append(checks, retry)
	resume := ssePollingCheck("server-sse-disconnect-resume", "ServerDisconnectResume", "Server resumes after Last-Event-ID reconnection", "INFO", "")
	if stats.toolResponse {
		resume.Details = map[string]any{"receivedToolResponse": true, "message": "tool response received on initial stream"}
		return append(checks, resume)
	}
	if stats.lastID == "" || sessionID == "" {
		resume.Details = map[string]any{"lastEventId": stats.lastID, "sessionId": sessionID, "message": "reconnection cannot be probed"}
		return append(checks, resume)
	}
	getCtx, getCancel := context.WithTimeout(ctx, 5*time.Second)
	defer getCancel()
	get, err := http.NewRequestWithContext(getCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		resume.Status, resume.ErrorMessage = "WARNING", err.Error()
		return append(checks, resume)
	}
	get.Header.Set("Accept", "text/event-stream")
	get.Header.Set("Mcp-Session-Id", sessionID)
	get.Header.Set("Mcp-Protocol-Version", version)
	get.Header.Set("Last-Event-Id", stats.lastID)
	continued, err := client.Do(get)
	if err != nil {
		resume.Status, resume.ErrorMessage = "WARNING", err.Error()
		return append(checks, resume)
	}
	defer continued.Body.Close()
	if continued.StatusCode == 405 {
		resume.Details = map[string]any{"statusCode": 405, "message": "standalone GET not supported"}
		return append(checks, resume)
	}
	if continued.StatusCode < 200 || continued.StatusCode >= 300 {
		resume.Status, resume.ErrorMessage = "WARNING", fmt.Sprintf("GET returned HTTP %d", continued.StatusCode)
		return append(checks, resume)
	}
	continuedStats := &pollingSSE{}
	if err := inspectPollingSSE(getCtx, continued.Body, continuedStats); err != nil {
		resume.Status, resume.ErrorMessage = "WARNING", err.Error()
		return append(checks, resume)
	}
	if continuedStats.toolResponse {
		resume.Status = "SUCCESS"
	} else {
		resume.Status, resume.ErrorMessage = "WARNING", "tool response missing after reconnection"
	}
	resume.Details = map[string]any{"lastEventIdUsed": stats.lastID, "receivedToolResponse": continuedStats.toolResponse}
	return append(checks, resume)
}
