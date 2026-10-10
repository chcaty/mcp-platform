package control

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mcp-platform/manager/internal/mcpclient"
	"github.com/mcp-platform/mcpapps"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// WithUserClient runs an internal operation against a per-route client. New
// Playground code should use WithSimulatedUserClient so management and MCP
// identities cannot be confused at the call site.
func (r *Registry) WithUserClient(ctx context.Context, id, authorization, requestID string, operation func(*mcpclient.Client) (any, error)) (any, error) {
	snapshot, ok := r.Get(id)
	if !ok || snapshot.Status != ServerConnected || snapshot.GatewayURL == "" {
		return nil, fmt.Errorf("MCP server %s is not connected", id)
	}
	return r.withClient(ctx, snapshot.GatewayURL, authorization, requestID, operation)
}

// WithAppsSDKClient uses the official Go SDK for an MCP Apps contract probe.
// The SDK selects the current core protocol and falls back for older peers.
func (r *Registry) WithAppsSDKClient(ctx context.Context, id, authorization string, operation func(*mcp.ClientSession) (any, error)) (any, error) {
	snapshot, ok := r.Get(id)
	if !ok || snapshot.Status != ServerConnected || snapshot.GatewayURL == "" {
		return nil, fmt.Errorf("MCP server %s is not connected", id)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "mcp-platform-app-check", Version: "0.1.0"},
		&mcp.ClientOptions{Capabilities: mcpapps.SDKClientCapabilities()})
	base := http.DefaultTransport
	httpClient := &http.Client{
		Transport: appCheckTransport{base: base, authorization: authorization},
		// A redirected probe must never forward the Manager's control credential
		// to a different endpoint, including one reached via a same-host redirect.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: snapshot.GatewayURL, HTTPClient: httpClient, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	return operation(session)
}

type appCheckTransport struct {
	base          http.RoundTripper
	authorization string
}

func (t appCheckTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	forwarded := request.Clone(request.Context())
	if t.authorization != "" {
		forwarded.Header.Set("Authorization", t.authorization)
	}
	return t.base.RoundTrip(forwarded)
}

// WithSimulatedUserClient runs one Playground operation as the explicitly
// configured simulated MCP user.
func (r *Registry) WithSimulatedUserClient(ctx context.Context, id string, credential SimulatedUserCredential, requestID string, operation func(*mcpclient.Client) (any, error)) (any, error) {
	return r.WithUserClient(ctx, id, credential.Authorization, requestID, operation)
}

// WithAggregateSimulatedUserClient runs one Playground operation against the
// aggregate route as the explicitly configured simulated MCP user.
func (r *Registry) WithAggregateSimulatedUserClient(ctx context.Context, credential SimulatedUserCredential, requestID string, operation func(*mcpclient.Client) (any, error)) (any, error) {
	return r.withClient(ctx, joinURL(r.options.GatewayBaseURL, "/mcp"), credential.Authorization, requestID, operation)
}

func (r *Registry) withClient(ctx context.Context, endpoint, authorization, requestID string, operation func(*mcpclient.Client) (any, error)) (any, error) {
	headers := make(map[string]string, 2)
	if authorization != "" {
		headers["Authorization"] = authorization
	}
	if requestID != "" {
		headers["X-Request-ID"] = requestID
	}
	client, err := mcpclient.Connect(ctx, endpoint, mcpclient.Options{
		ClientName:    "mcp-platform-playground",
		ClientVersion: "0.1.0",
		Headers:       headers,
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = client.Close() }()
	return operation(client)
}

// connect opens a client, retrying until GATEWAY_CONNECT_TIMEOUT_MS elapses.
func (r *Registry) connect(ctx context.Context, endpoint, bearerToken string) (*mcpclient.Client, error) {
	deadline := time.Now().Add(connectTimeout())
	var lastErr error
	for {
		headers := map[string]string{}
		if bearerToken != "" {
			headers["Authorization"] = "Bearer " + bearerToken
		}
		client, err := mcpclient.Connect(ctx, endpoint, mcpclient.Options{
			ClientName:    "mcp-platform-manager",
			ClientVersion: "0.1.0",
			Headers:       headers,
		})
		if err == nil {
			return client, nil
		}
		lastErr = err
		if time.Now().After(deadline) || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("Gateway did not expose the route")
	}
	return nil, lastErr
}

func connectTimeout() time.Duration {
	raw := os.Getenv("GATEWAY_CONNECT_TIMEOUT_MS")
	if raw == "" {
		return 10 * time.Second
	}
	ms, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || ms <= 0 {
		return 10 * time.Second
	}
	return time.Duration(ms) * time.Millisecond
}

func joinURL(base, path string) string {
	return strings.TrimRight(base, "/") + path
}
