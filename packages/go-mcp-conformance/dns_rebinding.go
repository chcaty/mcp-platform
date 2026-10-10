package mcpconformance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// RunDNSRebinding ports the official localhost Host/Origin protection scenario.
// The scenario intentionally fails on non-localhost URLs, matching upstream.
func RunDNSRebinding(ctx context.Context, endpoint, version string, httpClient *http.Client) []Check {
	const rejectedID, acceptedID = "localhost-host-rebinding-rejected", "localhost-host-valid-accepted"
	const rejectedName, acceptedName = "DNSRebindingRejected", "LocalhostHostAccepted"
	const rejectedDescription = "Server rejects requests with non-localhost Host/Origin headers"
	const acceptedDescription = "Server accepts requests with valid localhost Host/Origin headers"
	rejected := newCheck(rejectedID, rejectedName, rejectedDescription, nil)
	accepted := newCheck(acceptedID, acceptedName, acceptedDescription, nil)
	parsed, err := url.Parse(endpoint)
	if err != nil {
		message := "Invalid server URL: " + err.Error()
		rejected.Status, accepted.Status = "FAILURE", "FAILURE"
		rejected.ErrorMessage, accepted.ErrorMessage = message, message
		return []Check{rejected, accepted}
	}
	hostname := strings.ToLower(parsed.Hostname())
	if hostname != "localhost" && hostname != "127.0.0.1" && hostname != "::1" {
		message := "DNS rebinding tests require a localhost server URL (localhost, 127.0.0.1, or [::1])"
		rejected.Status, accepted.Status = "FAILURE", "FAILURE"
		rejected.ErrorMessage, accepted.ErrorMessage = message, message
		rejected.Details = map[string]any{"serverUrl": endpoint, "reason": "non-localhost-url"}
		accepted.Details = rejected.Details
		return []Check{rejected, accepted}
	}
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	attacker := "evil.example.com"
	bad, err := dnsProbe(ctx, httpClient, endpoint, version, attacker)
	rejected.Details = map[string]any{"hostHeader": attacker, "originHeader": "http://" + attacker}
	if err != nil {
		rejected.Status = "FAILURE"
		rejected.ErrorMessage = "Request failed: " + err.Error()
	} else {
		rejected.Details["statusCode"] = bad.Status
		if bad.Status < 400 || bad.Status >= 500 {
			rejected.Status = "FAILURE"
			rejected.ErrorMessage = fmt.Sprintf("Expected HTTP 4xx for invalid Host/Origin headers, got %d", bad.Status)
		}
	}
	validHost := parsed.Host
	good, err := dnsProbe(ctx, httpClient, endpoint, version, validHost)
	accepted.Details = map[string]any{"hostHeader": validHost, "originHeader": "http://" + validHost}
	if err != nil {
		accepted.Status = "FAILURE"
		accepted.ErrorMessage = "Request failed: " + err.Error()
		return []Check{rejected, accepted}
	}
	accepted.Details["statusCode"] = good.Status
	if good.Status < 200 || good.Status >= 300 {
		accepted.Status = "FAILURE"
		accepted.ErrorMessage = fmt.Sprintf("Expected HTTP 2xx for valid localhost Host/Origin headers, got %d", good.Status)
	} else if version < "2026-07-28" {
		status, err := dnsInitialized(ctx, httpClient, endpoint, version, validHost, good.SessionID)
		accepted.Details["initializedNotification"] = map[string]any{"statusCode": status, "sessionIdSent": good.SessionID}
		if err != nil {
			accepted.Status = "FAILURE"
			accepted.ErrorMessage = "Request failed: " + err.Error()
		} else if status < 200 || status >= 300 {
			accepted.Status = "FAILURE"
			accepted.ErrorMessage = fmt.Sprintf("Expected HTTP 2xx for initialized notification after valid localhost initialize, got %d", status)
		}
	}
	if good.SessionID != "" {
		terminateRawSession(ctx, httpClient, endpoint, version, good.SessionID)
	}
	return []Check{rejected, accepted}
}

type dnsProbeResult struct {
	Status    int
	SessionID string
}

func dnsProbe(ctx context.Context, client *http.Client, endpoint, version, host string) (dnsProbeResult, error) {
	method := "initialize"
	params := map[string]any{
		"protocolVersion": version, "capabilities": map[string]any{},
		"clientInfo": map[string]string{"name": "conformance-dns-rebinding-test", "version": "1.0.0"},
	}
	if version >= "2026-07-28" {
		method = "server/discover"
		params = map[string]any{"_meta": map[string]any{
			"io.modelcontextprotocol/protocolVersion":    version,
			"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "conformance-dns-rebinding-test", "version": "1.0.0"},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		}}
	}
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		return dnsProbeResult{}, err
	}
	request, cancel, err := dnsRequest(ctx, endpoint, version, host, method, body)
	if err != nil {
		return dnsProbeResult{}, err
	}
	defer cancel()
	response, err := client.Do(request)
	if err != nil {
		return dnsProbeResult{}, err
	}
	_ = response.Body.Close()
	return dnsProbeResult{Status: response.StatusCode, SessionID: response.Header.Get("Mcp-Session-Id")}, nil
}

func dnsInitialized(ctx context.Context, client *http.Client, endpoint, version, host, sessionID string) (int, error) {
	body := []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	request, cancel, err := dnsRequest(ctx, endpoint, version, host, "notifications/initialized", body)
	if err != nil {
		return 0, err
	}
	defer cancel()
	if sessionID != "" {
		request.Header.Set("Mcp-Session-Id", sessionID)
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	_ = response.Body.Close()
	return response.StatusCode, nil
}

func dnsRequest(ctx context.Context, endpoint, version, host, method string, body []byte) (*http.Request, context.CancelFunc, error) {
	requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	request, err := http.NewRequestWithContext(requestCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		cancel()
		return nil, nil, err
	}
	request.Host = host
	request.Header.Set("Origin", "http://"+host)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("MCP-Protocol-Version", version)
	request.Header.Set("Mcp-Method", method)
	return request, cancel, nil
}
