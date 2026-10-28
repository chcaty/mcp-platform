package registry

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	"github.com/mcp-platform/mcpapps"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// WithUserClient runs an operation against a per-route client. Callers supply
// the selected MCP user authorization, never a Manager session credential.
func (r *Registry) WithUserClient(ctx context.Context, id, authorization, requestID string, operation func(*mcpclient.Client) (any, error)) (any, error) {
	snapshot, ok := r.Get(id)
	if !ok || snapshot.Status != mcpstate.ServerConnected || snapshot.GatewayURL == "" {
		return nil, fmt.Errorf("MCP server %s is not connected", id)
	}
	return r.withClient(ctx, snapshot.GatewayURL, authorization, requestID, operation)
}

// WithAppsSDKClient uses the official Go SDK for an MCP Apps contract probe.
// The SDK selects the current core protocol and falls back for older peers.
func (r *Registry) WithAppsSDKClient(ctx context.Context, id, authorization string, operation func(*mcp.ClientSession) (any, error)) (any, error) {
	ctx, done, err := r.beginOperation(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	snapshot, ok := r.Get(id)
	if !ok || snapshot.Status != mcpstate.ServerConnected || snapshot.GatewayURL == "" {
		return nil, fmt.Errorf("MCP server %s is not connected", id)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "mcp-platform-app-check", Version: "0.1.0"},
		&mcp.ClientOptions{Capabilities: mcpapps.SDKClientCapabilities()})
	base := http.DefaultTransport
	httpClient := &http.Client{
		Transport: appCheckTransport{base: base, authorization: authorization, lifetime: ctx},
		// A redirected probe must never forward the Manager's control credential
		// to a different endpoint, including one reached via a same-host redirect.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: snapshot.GatewayURL, HTTPClient: httpClient, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, err
	}
	defer closeClientOnCancellation(ctx, session.Close)()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return operation(session)
}

type appCheckTransport struct {
	base          http.RoundTripper
	authorization string
	lifetime      context.Context
}

func (t appCheckTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	// SDK session close is graceful, and cancellation notifications deliberately
	// detach from the RPC context. Bound all HTTP traffic to the probe lifetime
	// so neither an RPC nor its cleanup can keep shutdown waiting on the peer.
	ctx, cancel := context.WithCancel(request.Context())
	stop := context.AfterFunc(t.lifetime, cancel)
	if t.lifetime.Err() != nil {
		cancel()
	}
	cleanup := func() { stop(); cancel() }
	forwarded := request.Clone(ctx)
	if t.authorization != "" {
		forwarded.Header.Set("Authorization", t.authorization)
	}
	response, err := t.base.RoundTrip(forwarded)
	if err != nil {
		cleanup()
		return nil, err
	}
	response.Body = &appCheckBody{ReadCloser: response.Body, cleanup: cleanup}
	return response, nil
}

type appCheckBody struct {
	io.ReadCloser
	cleanup func()
}

func (b *appCheckBody) Close() error {
	defer b.cleanup()
	return b.ReadCloser.Close()
}

// WithAggregateUserClient runs an operation against the aggregate Gateway route.
func (r *Registry) WithAggregateUserClient(ctx context.Context, authorization, requestID string, operation func(*mcpclient.Client) (any, error)) (any, error) {
	return r.withClient(ctx, joinURL(r.options.GatewayBaseURL, "/mcp"), authorization, requestID, operation)
}

func (r *Registry) withClient(ctx context.Context, endpoint, authorization, requestID string, operation func(*mcpclient.Client) (any, error)) (any, error) {
	ctx, done, err := r.beginOperation(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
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
	defer closeClientOnCancellation(ctx, client.Close)()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return operation(client)
}

// Operations receive a client rather than our joined context. Closing that
// client cancels their RPCs even when a callback uses its original context.
// The returned cleanup waits for the closer so shutdown cannot finish early.
func closeClientOnCancellation(ctx context.Context, closeClient func() error) func() {
	closeOnce := sync.OnceValue(closeClient)
	stop := context.AfterFunc(ctx, func() { _ = closeOnce() })
	return func() {
		stop()
		_ = closeOnce()
	}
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
