package mcpconformance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

func sessionLifecycleCheck(id, name, description, status, message string) Check {
	check := newCheck(id, name, description, nil)
	check.Status, check.ErrorMessage = status, message
	check.SpecReferences = []SpecReference{{ID: "MCP-Session-Management", URL: "https://modelcontextprotocol.io/specification/2025-11-25/basic/transports#session-management"}}
	return check
}

// RunSessionLifecycle probes DELETE termination on a server-issued session.
// It applies to stateful protocol versions only.
func RunSessionLifecycle(ctx context.Context, endpoint, version string, client *http.Client) []Check {
	if client == nil {
		client = http.DefaultClient
	}
	if version >= "2026-07-28" {
		return []Check{sessionLifecycleCheck("server-session-lifecycle-skipped", "SessionLifecycleSkipped", "Session lifecycle does not apply to stateless MCP", "INFO", "")}
	}
	initCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	initBody, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": version, "capabilities": map[string]any{}, "clientInfo": map[string]string{"name": "conformance-session-lifecycle-test", "version": "1.0.0"}}})
	initRequest, err := http.NewRequestWithContext(initCtx, http.MethodPost, endpoint, bytes.NewReader(initBody))
	if err != nil {
		return []Check{sessionLifecycleCheck("server-session-lifecycle-error", "SessionLifecycleError", "Session lifecycle test execution", "FAILURE", err.Error())}
	}
	initRequest.Header.Set("Content-Type", "application/json")
	initRequest.Header.Set("Accept", "application/json, text/event-stream")
	initResponse, err := client.Do(initRequest)
	if err != nil {
		return []Check{sessionLifecycleCheck("server-session-lifecycle-error", "SessionLifecycleError", "Session lifecycle test execution", "FAILURE", err.Error())}
	}
	if initResponse.StatusCode < 200 || initResponse.StatusCode >= 300 {
		initResponse.Body.Close()
		return []Check{sessionLifecycleCheck("server-session-lifecycle-error", "SessionLifecycleError", "Session lifecycle test execution", "FAILURE", fmt.Sprintf("initialize returned HTTP %d", initResponse.StatusCode))}
	}
	sessionID := initResponse.Header.Get("Mcp-Session-Id")
	if sessionID == "" {
		initResponse.Body.Close()
		return []Check{sessionLifecycleCheck("server-session-lifecycle-skipped", "SessionLifecycleSkipped", "Server is stateless; lifecycle checks do not apply", "INFO", "")}
	}
	cleanupVersion, cleanupNeeded := version, true
	defer func() {
		if cleanupNeeded {
			// The probe owns this session even when initialization fails or its
			// caller cancels. Cleanup has its own bounded best-effort budget.
			terminateRawSession(context.WithoutCancel(ctx), client, endpoint, cleanupVersion, sessionID)
		}
	}()
	initializeMessage, readErr := readMatchingRPC(initCtx, initResponse, 1)
	initResponse.Body.Close()
	negotiated, ok := objectField(initializeMessage, "result")["protocolVersion"].(string)
	if readErr != nil || !ok || negotiated == "" {
		return []Check{sessionLifecycleCheck("server-session-lifecycle-error", "SessionLifecycleError", "Session lifecycle test execution", "FAILURE", fmt.Sprintf("invalid initialize response: %v", readErr))}
	}
	cleanupVersion = negotiated
	post := func(body []byte) (int, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return 0, err
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json, text/event-stream")
		request.Header.Set("Mcp-Protocol-Version", negotiated)
		request.Header.Set("Mcp-Session-Id", sessionID)
		response, err := client.Do(request)
		if err != nil {
			return 0, err
		}
		response.Body.Close()
		return response.StatusCode, nil
	}
	initializedStatus, err := post([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	if err != nil {
		return []Check{sessionLifecycleCheck("server-session-lifecycle-error", "SessionLifecycleError", "Session lifecycle test execution", "FAILURE", err.Error())}
	}
	if initializedStatus < 200 || initializedStatus >= 300 {
		return []Check{sessionLifecycleCheck("server-session-initialized-accepted", "SessionInitializedAccepted", "Initialized notification accepted", "FAILURE", fmt.Sprintf("HTTP %d", initializedStatus)), sessionLifecycleCheck("server-session-delete-accepted", "SessionDeleteAccepted", "DELETE session accepted", "SKIPPED", "initialized notification rejected"), sessionLifecycleCheck("server-session-terminated-returns-404", "SessionTerminatedReturns404", "Terminated session returns 404", "SKIPPED", "initialized notification rejected")}
	}
	checks := []Check{sessionLifecycleCheck("server-session-initialized-accepted", "SessionInitializedAccepted", "Initialized notification accepted", "SUCCESS", "")}
	deleteRequest, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return append(checks, sessionLifecycleCheck("server-session-lifecycle-error", "SessionLifecycleError", "Session lifecycle test execution", "FAILURE", err.Error()))
	}
	deleteRequest.Header.Set("Mcp-Session-Id", sessionID)
	deleteRequest.Header.Set("Mcp-Protocol-Version", negotiated)
	deleted, err := client.Do(deleteRequest)
	if err != nil {
		return append(checks, sessionLifecycleCheck("server-session-lifecycle-error", "SessionLifecycleError", "Session lifecycle test execution", "FAILURE", err.Error()))
	}
	deleted.Body.Close()
	deleteStatus := deleted.StatusCode
	if deleteStatus >= 200 && deleteStatus < 300 || deleteStatus == 404 || deleteStatus == 405 {
		// Successful termination needs no second DELETE. A peer that explicitly
		// declines termination cannot be cleaned up by repeating the request.
		cleanupNeeded = false
	}
	if deleteStatus == 405 {
		return append(checks, sessionLifecycleCheck("server-session-delete-accepted", "SessionDeleteAccepted", "DELETE session accepted", "SKIPPED", "explicit DELETE not supported"), sessionLifecycleCheck("server-session-terminated-returns-404", "SessionTerminatedReturns404", "Terminated session returns 404", "SKIPPED", "DELETE not supported"))
	}
	if (deleteStatus < 200 || deleteStatus >= 300) && deleteStatus != 404 {
		return append(checks, sessionLifecycleCheck("server-session-delete-accepted", "SessionDeleteAccepted", "DELETE session accepted", "WARNING", fmt.Sprintf("unexpected HTTP %d", deleteStatus)), sessionLifecycleCheck("server-session-terminated-returns-404", "SessionTerminatedReturns404", "Terminated session returns 404", "SKIPPED", "termination unconfirmed"))
	}
	followup, err := post([]byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`))
	if err != nil {
		return append(checks, sessionLifecycleCheck("server-session-lifecycle-error", "SessionLifecycleError", "Session lifecycle test execution", "FAILURE", err.Error()))
	}
	if deleteStatus == 404 && followup != 404 {
		return append(checks, sessionLifecycleCheck("server-session-delete-accepted", "SessionDeleteAccepted", "DELETE session accepted", "WARNING", "DELETE returned 404 but session still responds"), sessionLifecycleCheck("server-session-terminated-returns-404", "SessionTerminatedReturns404", "Terminated session returns 404", "SKIPPED", "termination unconfirmed"))
	}
	checks = append(checks, sessionLifecycleCheck("server-session-delete-accepted", "SessionDeleteAccepted", "DELETE session accepted", "SUCCESS", ""))
	status, message := "SUCCESS", ""
	if followup != 404 {
		status, message = "FAILURE", fmt.Sprintf("expected HTTP 404, got %d", followup)
	}
	return append(checks, sessionLifecycleCheck("server-session-terminated-returns-404", "SessionTerminatedReturns404", "Terminated session returns 404", status, message))
}
