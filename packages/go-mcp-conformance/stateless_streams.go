package mcpconformance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"strings"
	"time"
)

func statelessMeta(version string, capabilities map[string]any) map[string]any {
	if capabilities == nil {
		capabilities = map[string]any{}
	}
	return map[string]any{
		"io.modelcontextprotocol/protocolVersion":    version,
		"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "conformance-client", "version": "1.0.0"},
		"io.modelcontextprotocol/clientCapabilities": capabilities,
	}
}

// listenStatelessFrames opens a bounded stateless response stream. The callback
// runs once after the first JSON frame so a fixture can mutate an active
// subscription before this stream closes.
func listenStatelessFrames(ctx context.Context, client *http.Client, endpoint, version, method string, params map[string]any, maxFrames int, timeout time.Duration, afterFirst func()) ([]map[string]any, error) {
	if client == nil {
		client = http.DefaultClient
	}
	streamCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	prepared := make(map[string]any, len(params)+1)
	for key, value := range params {
		prepared[key] = value
	}
	meta := statelessMeta(version, nil)
	if overrides, ok := prepared["_meta"].(map[string]any); ok {
		for key, value := range overrides {
			meta[key] = value
		}
	}
	prepared["_meta"] = meta
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 900, "method": method, "params": prepared})
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(streamCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("Mcp-Protocol-Version", version)
	request.Header.Set("Mcp-Method", method)
	if name, ok := prepared["name"].(string); ok && method == "tools/call" {
		request.Header.Set("Mcp-Name", name)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var frames []map[string]any
	var decodeErr error
	consume := func(data string) bool {
		var frame map[string]any
		if err := json.Unmarshal([]byte(data), &frame); err != nil {
			decodeErr = fmt.Errorf("decode stream frame: %w", err)
			return false
		}
		if frame == nil {
			decodeErr = fmt.Errorf("stream frame must be an object")
			return false
		}
		frames = append(frames, frame)
		if len(frames) == 1 && afterFirst != nil {
			afterFirst()
		}
		return len(frames) < maxFrames
	}
	var readErr error
	contentType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if contentType == "text/event-stream" {
		readErr = readSSE(streamCtx, response.Body, func(event sseEvent) bool {
			return !event.HasData || consume(event.Data)
		})
	} else {
		// A non-streaming JSON result is one whole document, not JSON lines.
		var frame map[string]any
		frame, readErr = readJSONMessage(response.Body)
		if readErr == nil && frame != nil {
			frames = append(frames, frame)
			if afterFirst != nil {
				afterFirst()
			}
		}
	}
	if decodeErr != nil {
		return frames, decodeErr
	}
	if readErr != nil && streamCtx.Err() == nil {
		return frames, readErr
	}
	if ctx.Err() != nil {
		return frames, ctx.Err()
	}
	return frames, nil
}

// RunStatelessResponseStreams ports the two SEP-2575 stream-containment and
// log-level checks. Both need official diagnostic tools on a test server.
func RunStatelessResponseStreams(ctx context.Context, endpoint, version string, client *http.Client) []Check {
	checks := make([]Check, 0, 2)
	listed, _ := sendStatelessRPC(ctx, client, endpoint, version, "tools/list", nil, 901)
	listedNames := map[string]bool{}
	if tools, ok := objectField(listed.Body, "result")["tools"].([]any); ok {
		for _, raw := range tools {
			if tool, ok := raw.(map[string]any); ok {
				if name, ok := tool["name"].(string); ok {
					listedNames[name] = true
				}
			}
		}
	}
	stream, err := listenStatelessFrames(ctx, client, endpoint, version, "tools/call", map[string]any{
		"name": "test_streaming_elicitation", "arguments": map[string]any{},
		"_meta": map[string]any{"io.modelcontextprotocol/clientCapabilities": map[string]any{"elicitation": map[string]any{}}},
	}, 3, 600*time.Millisecond, nil)
	containment := newCheck("sep-2575-http-server-no-independent-requests-on-stream", "HttpServerNoIndependentRequestsOnStream", "Request stream contains only IncompleteResult, never independent JSON-RPC requests", nil)
	containment.Details = map[string]any{"frames": stream}
	if err != nil || len(stream) == 0 {
		containment.Status, containment.ErrorMessage = "FAILURE", fmt.Sprintf("Failed to receive progressive stream frames: %v", err)
	} else {
		allErrors := true
		for _, frame := range stream {
			if frame["error"] == nil {
				allErrors = false
			}
			if method, ok := frame["method"].(string); ok && !strings.HasPrefix(method, "notifications/") {
				containment.Status, containment.ErrorMessage = "FAILURE", "Server emitted independent JSON-RPC request inside response stream"
			}
		}
		if allErrors {
			containment.Status, containment.ErrorMessage = "FAILURE", "Streaming diagnostic tool could not be exercised"
			containment.Details["untestable"] = true
			containment.Details["toolListed"] = listedNames["test_streaming_elicitation"]
		}
	}
	checks = append(checks, containment)
	logs, err := listenStatelessFrames(ctx, client, endpoint, version, "tools/call", map[string]any{"name": "test_logging_tool", "arguments": map[string]any{}}, 3, 500*time.Millisecond, nil)
	noLog := newCheck("sep-2575-server-no-log-without-loglevel", "ServerNoLogWithoutLogLevel", "No notifications/message when request omits _meta logLevel", nil)
	noLog.Details = map[string]any{"frames": logs}
	if err != nil || len(logs) == 0 {
		noLog.Status, noLog.ErrorMessage = "FAILURE", fmt.Sprintf("Logging diagnostic stream unavailable: %v", err)
	} else {
		allErrors := true
		for _, frame := range logs {
			if frame["error"] == nil {
				allErrors = false
			}
			if frame["method"] == "notifications/message" {
				noLog.Status, noLog.ErrorMessage = "FAILURE", "Server emitted notifications/message without a requested logLevel"
			}
		}
		if allErrors {
			noLog.Status, noLog.ErrorMessage = "FAILURE", "Logging diagnostic tool could not be exercised"
			noLog.Details["untestable"] = true
			noLog.Details["toolListed"] = listedNames["test_logging_tool"]
		}
	}
	return append(checks, noLog)
}
