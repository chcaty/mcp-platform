package mcpconformance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// RunSSEMultipleStreams ports the official SEP-1699 concurrent POST scenario.
// It accepts either JSON responses or independently readable SSE responses.
func RunSSEMultipleStreams(ctx context.Context, endpoint, version string, client *http.Client) []Check {
	if client == nil {
		client = http.DefaultClient
	}
	stateless := version >= "2026-07-28"
	sessionID := ""
	if !stateless {
		var err error
		sessionID, version, err = openLegacySSESession(ctx, client, endpoint, version)
		if err != nil {
			return []Check{failure("server-sse-multiple-streams-error", "ServerSSEMultipleStreamsTest", "Test server multiple SSE streams behavior", "Error: "+err.Error())}
		}
		if sessionID == "" {
			check := newCheck("server-sse-multiple-streams-session", "ServerSSEMultipleStreamsSession", "Server provides session ID for multiple streams test", nil)
			check.Status = "WARNING"
			check.Details = map[string]any{"message": "Server did not provide session ID - multiple streams test may not work correctly"}
			return []Check{check}
		}
		defer terminateRawSession(ctx, client, endpoint, version, sessionID)
	}

	type streamResult struct {
		index       int
		status      int
		contentType string
		event       bool
		readError   string
		err         error
	}
	results := make([]streamResult, 3)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			result := streamResult{index: i}
			defer func() { results[i] = result }()
			params := map[string]any{}
			if stateless {
				params["_meta"] = map[string]any{
					"io.modelcontextprotocol/protocolVersion":    version,
					"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "conformance-test-client", "version": "1.0.0"},
					"io.modelcontextprotocol/clientCapabilities": map[string]any{},
				}
			}
			body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1000 + i, "method": "tools/list", "params": params})
			requestCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			request, err := http.NewRequestWithContext(requestCtx, http.MethodPost, endpoint, bytes.NewReader(body))
			if err != nil {
				result.err = err
				return
			}
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Accept", "text/event-stream, application/json")
			request.Header.Set("Mcp-Protocol-Version", version)
			if stateless {
				request.Header.Set("Mcp-Method", "tools/list")
			} else {
				request.Header.Set("Mcp-Session-Id", sessionID)
			}
			response, err := client.Do(request)
			if err != nil {
				result.err = err
				return
			}
			defer response.Body.Close()
			result.status = response.StatusCode
			result.contentType = response.Header.Get("Content-Type")
			if !strings.Contains(result.contentType, "text/event-stream") || response.StatusCode < 200 || response.StatusCode >= 300 {
				return
			}
			// The official runner counts a quiet stream as functional after two
			// seconds. Reading remains bounded by this request's context.
			type readOutcome struct {
				event bool
				err   error
			}
			readResult := make(chan readOutcome, 1)
			go func() {
				observed := false
				err := readSSE(requestCtx, response.Body, func(event sseEvent) bool {
					observed = event.HasData
					return !observed
				})
				readResult <- readOutcome{event: observed, err: err}
			}()
			select {
			case outcome := <-readResult:
				result.event = outcome.event
				if outcome.err != nil {
					result.readError = outcome.err.Error()
				}
			case <-time.After(2 * time.Second):
				// No event is allowed. Closing the body unblocks the reader.
			}
		}(i)
	}
	wg.Wait()
	statuses := make([]int, len(results))
	contentTypes := make([]string, len(results))
	eventResults := make([]map[string]any, len(results))
	accepted, sseCount, functional := 0, 0, 0
	for i, result := range results {
		if result.err != nil {
			return []Check{failure("server-sse-multiple-streams-error", "ServerSSEMultipleStreamsTest", "Test server multiple SSE streams behavior", "Error: "+result.err.Error())}
		}
		statuses[i], contentTypes[i] = result.status, result.contentType
		if result.status == http.StatusOK {
			accepted++
		}
		if strings.Contains(result.contentType, "text/event-stream") {
			sseCount++
			eventResults[i] = map[string]any{"index": i, "type": "sse", "event": result.event}
			if result.readError != "" {
				eventResults[i]["error"] = result.readError
			} else if result.status >= 200 && result.status < 300 {
				functional++
			}
		} else {
			eventResults[i] = map[string]any{"index": i, "type": "json", "skipped": true}
		}
	}
	acceptCheck := newCheck("server-accepts-multiple-post-streams", "ServerAcceptsMultiplePostStreams", "Server allows multiple concurrent POST requests (each may return SSE or JSON)", nil)
	acceptCheck.Details = map[string]any{"numStreamsAttempted": 3, "numStreamsAccepted": accepted, "numSseStreams": sseCount, "statuses": statuses, "contentTypes": contentTypes}
	if accepted != 3 {
		acceptCheck.Status = "FAILURE"
		acceptCheck.ErrorMessage = fmt.Sprintf("Server rejected some requests. Statuses: %d, %d, %d", statuses[0], statuses[1], statuses[2])
	}
	streamCheck := newCheck("server-sse-streams-functional", "ServerSSEStreamsFunctional", "Multiple POST SSE streams should be functional", nil)
	streamCheck.Details = map[string]any{"numSseStreams": sseCount, "functionalSseStreams": functional, "results": eventResults}
	switch {
	case sseCount == 0:
		streamCheck.Status = "INFO"
		streamCheck.Description = "Server returned JSON responses (SSE streams optional)"
		streamCheck.Details["message"] = "Server returned JSON for all requests - SSE streaming is optional"
	case functional == sseCount:
	case functional > 0:
		streamCheck.Status = "WARNING"
	default:
		streamCheck.Status = "FAILURE"
	}
	if functional < sseCount {
		streamCheck.ErrorMessage = fmt.Sprintf("Only %d/%d SSE streams were functional", functional, sseCount)
	}
	return []Check{acceptCheck, streamCheck}
}

func openLegacySSESession(ctx context.Context, client *http.Client, endpoint, version string) (string, string, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{
		"protocolVersion": version, "capabilities": map[string]any{"sampling": map[string]any{}, "elicitation": map[string]any{}},
		"clientInfo": map[string]string{"name": "conformance-test-client", "version": "1.0.0"},
	}})
	request, err := http.NewRequestWithContext(probeCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	response, err := client.Do(request)
	if err != nil {
		return "", "", err
	}
	sessionID := response.Header.Get("Mcp-Session-Id")
	success := false
	defer func() {
		if !success && sessionID != "" {
			terminateRawSession(context.WithoutCancel(ctx), client, endpoint, version, sessionID)
		}
	}()
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", "", fmt.Errorf("initialize returned HTTP %d", response.StatusCode)
	}
	message, err := readMatchingRPC(probeCtx, response, 1)
	if err != nil {
		return "", "", fmt.Errorf("initialize: %w", err)
	}
	negotiated, ok := objectField(message, "result")["protocolVersion"].(string)
	if !ok || negotiated == "" {
		return "", "", fmt.Errorf("initialize result has no protocolVersion")
	}
	version = negotiated
	if err := response.Body.Close(); err != nil {
		return "", "", fmt.Errorf("close initialize response: %w", err)
	}
	notification := []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	request, err = http.NewRequestWithContext(probeCtx, http.MethodPost, endpoint, bytes.NewReader(notification))
	if err != nil {
		return "", "", err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("Mcp-Protocol-Version", version)
	if sessionID != "" {
		request.Header.Set("Mcp-Session-Id", sessionID)
	}
	response, err = client.Do(request)
	if err != nil {
		return "", "", err
	}
	_ = response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", "", fmt.Errorf("initialized notification returned HTTP %d", response.StatusCode)
	}
	success = true
	return sessionID, version, nil
}
