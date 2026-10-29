package mcpconformance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// RunLegacyInitialize ports the official 2025-11-25 server-initialize scenario.
// It makes its own SDK connection and a separate bounded raw HTTP request to
// inspect the MCP-Session-Id response header, which the SDK does not expose.
func RunLegacyInitialize(ctx context.Context, endpoint, version string, httpClient *http.Client) []Check {
	const id, name, description = "server-initialize", "ServerInitialize", "Server responds to initialize request with valid structure"
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "mcp-conformance-go", Version: "0.1.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: endpoint, HTTPClient: httpClient, DisableStandaloneSSE: true,
	}, &mcp.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		return []Check{failure(id, name, description, "Failed to initialize: "+err.Error())}
	}
	_ = session.Close()
	initialized := newCheck(id, name, description, nil)
	initialized.Details = map[string]any{"serverUrl": endpoint, "connected": true}
	sessionIDCheck := checkRawSessionID(ctx, httpClient, endpoint, version)
	return []Check{initialized, sessionIDCheck}
}

func checkRawSessionID(ctx context.Context, client *http.Client, endpoint, version string) Check {
	const id, name, description = "server-session-id-visible-ascii", "ServerSessionIdVisibleAscii", "Server-provided session ID uses only visible ASCII characters"
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]string{"name": "conformance-session-id-test", "version": "1.0.0"},
		},
	})
	if err != nil {
		return failure(id, name, description, "Failed to encode initialize request: "+err.Error())
	}
	request, err := http.NewRequestWithContext(probeCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return failure(id, name, description, "Failed to create initialize request: "+err.Error())
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("mcp-protocol-version", version)
	response, err := client.Do(request)
	if err != nil {
		return failure(id, name, description, "Failed to send initialize request for session ID check: "+err.Error())
	}
	sessionID := response.Header.Get("Mcp-Session-Id")
	// Only the header is needed; an SSE response body can remain open forever.
	_ = response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return failure(id, name, description, fmt.Sprintf("Initialize session ID probe returned HTTP %d", response.StatusCode))
	}
	if sessionID != "" {
		defer terminateRawSession(ctx, client, endpoint, version, sessionID)
	}
	check := newCheck(id, name, description, nil)
	if sessionID == "" {
		check.Status = "INFO"
		check.Details = map[string]any{"message": "Server did not provide an MCP-Session-Id header (session ID is optional)"}
		return check
	}
	check.Details = map[string]any{"sessionId": sessionID}
	if visibleASCIIError(sessionID) != nil {
		check.Status = "FAILURE"
		check.ErrorMessage = "Session ID contains characters outside visible ASCII range (0x21-0x7E)"
	}
	return check
}

func terminateRawSession(ctx context.Context, client *http.Client, endpoint, version, sessionID string) {
	// A probe still owns its session after caller cancellation. Cleanup keeps
	// request values but uses a separate bounded lifetime.
	deleteCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(deleteCtx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return
	}
	request.Header.Set("Mcp-Session-Id", sessionID)
	request.Header.Set("mcp-protocol-version", version)
	response, err := client.Do(request)
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	_ = response.Body.Close()
}

func visibleASCIIError(value string) error {
	for i := 0; i < len(value); i++ {
		if value[i] < 0x21 || value[i] > 0x7e {
			return fmt.Errorf("byte %d is outside visible ASCII", i)
		}
	}
	return nil
}
