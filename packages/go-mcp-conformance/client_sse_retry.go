package mcpconformance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"
)

// RunClientSSERetry ports the SEP-1699 old-protocol graceful reconnect,
// retry-delay, and Last-Event-ID client checks.
func RunClientSSERetry(ctx context.Context, process ClientProcess) []Check {
	if process.Executable == "" {
		return []Check{failure("client-sse-graceful-reconnect", "ClientGracefulReconnect", "Client reconnects via GET after SSE stream closes", "client executable is required")}
	}
	return runClientSSERetry(ctx, func(ctx context.Context, url string) error {
		return runClientProcess(ctx, process, "sse-retry", "2025-11-25", url)
	})
}

func runClientSSERetry(ctx context.Context, drive func(context.Context, string) error) []Check {
	const retryDelay = 500 * time.Millisecond
	var mu sync.Mutex
	var closedAt, reconnectedAt time.Time
	var getCount, eventCounter int
	var lastIDs []string
	var pendingID any
	const sessionID = "conformance-sse-retry-session"
	handler := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			mu.Lock()
			getCount++
			reconnectedAt = time.Now()
			if last := request.Header.Get("Last-Event-Id"); last != "" {
				lastIDs = append(lastIDs, last)
			}
			eventCounter++
			primingID := eventCounter
			responseID := pendingID
			if pendingID != nil {
				eventCounter++
				pendingID = nil
			}
			responseEventID := eventCounter
			mu.Unlock()
			writer.Header().Set("Content-Type", "text/event-stream")
			writer.Header().Set("Cache-Control", "no-cache")
			writer.Header().Set("Mcp-Session-Id", sessionID)
			_, _ = fmt.Fprintf(writer, "id: event-%d\nretry: %d\ndata: \n\n", primingID, retryDelay.Milliseconds())
			if responseID != nil {
				message, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": responseID, "result": map[string]any{"content": []map[string]string{{"type": "text", "text": "Reconnection test completed successfully"}}}})
				_, _ = fmt.Fprintf(writer, "event: message\nid: event-%d\ndata: %s\n\n", responseEventID, message)
			}
			return
		}
		if request.Method != http.MethodPost {
			writer.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		defer request.Body.Close()
		var rpc struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if json.NewDecoder(request.Body).Decode(&rpc) != nil {
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		if rpc.ID == nil {
			writer.WriteHeader(http.StatusAccepted)
			return
		}
		writer.Header().Set("Mcp-Session-Id", sessionID)
		if rpc.Method == "tools/call" {
			mu.Lock()
			pendingID = rpc.ID
			eventCounter++
			primingID := eventCounter
			mu.Unlock()
			writer.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintf(writer, "id: event-%d\nretry: %d\ndata: \n\n", primingID, retryDelay.Milliseconds())
			if flusher, ok := writer.(http.Flusher); ok {
				flusher.Flush()
			}
			select {
			case <-time.After(50 * time.Millisecond):
			case <-request.Context().Done():
			}
			mu.Lock()
			closedAt = time.Now()
			mu.Unlock()
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		result := map[string]any{}
		if rpc.Method == "initialize" {
			result = map[string]any{"protocolVersion": "2025-11-25", "serverInfo": map[string]string{"name": "sse-retry-test-server", "version": "1.0.0"}, "capabilities": map[string]any{"tools": map[string]any{}}}
		}
		if rpc.Method == "tools/list" {
			result = map[string]any{"tools": []map[string]any{{"name": "test_reconnection", "description": "Triggers SSE stream closure", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "required": []any{}}}}}
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	driveErr := drive(ctx, server.URL)
	mu.Lock()
	defer mu.Unlock()
	reconnect := newCheck("client-sse-graceful-reconnect", "ClientGracefulReconnect", "Client reconnects via GET after SSE stream closes gracefully", nil)
	reconnect.Details = map[string]any{"getConnectionCount": getCount, "retryValue": retryDelay.Milliseconds()}
	if driveErr != nil {
		reconnect.Details["processError"] = driveErr.Error()
	}
	if getCount < 1 {
		reconnect.Status, reconnect.ErrorMessage = "FAILURE", "Client did not attempt GET reconnection after stream closure"
		return []Check{reconnect}
	}
	timing := newCheck("client-sse-retry-timing", "ClientRespectsRetryField", "Client waits the SSE retry interval before reconnecting", nil)
	if closedAt.IsZero() || reconnectedAt.IsZero() {
		timing.Status, timing.ErrorMessage = "INFO", "Could not measure timing: stream close or GET reconnection time not recorded"
		timing.Details = map[string]any{"getConnectionCount": getCount}
	} else {
		actual := reconnectedAt.Sub(closedAt)
		timing.Details = map[string]any{"expectedRetryMs": retryDelay.Milliseconds(), "actualDelayMs": actual.Milliseconds(), "minAcceptableMs": 450, "earlyToleranceMs": 50, "getConnectionCount": getCount}
		if actual < 450*time.Millisecond {
			timing.Status, timing.ErrorMessage = "FAILURE", fmt.Sprintf("Client reconnected too early (%dms instead of 500ms)", actual.Milliseconds())
		}
	}
	lastID := newCheck("client-sse-last-event-id", "ClientSendsLastEventId", "Client SHOULD send Last-Event-ID on reconnection", nil)
	lastID.Details = map[string]any{"hasLastEventId": len(lastIDs) > 0, "lastEventIds": lastIDs, "getConnectionCount": getCount}
	if len(lastIDs) == 0 {
		lastID.Status, lastID.ErrorMessage = "WARNING", "Client did not send Last-Event-ID on reconnection"
	}
	return []Check{reconnect, timing, lastID}
}
