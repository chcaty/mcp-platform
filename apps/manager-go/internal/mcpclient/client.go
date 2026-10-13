package mcpclient

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// Protocol facts.
const (
	// requestedProtocolVersion is offered in the initialize handshake. The Go
	// client prefers the newest stateful revision; a server may negotiate an older
	// one and the negotiated
	// value is what this client reports and echoes in MCP-Protocol-Version.
	requestedProtocolVersion = "2025-11-25"
	statelessProtocolVersion = "2026-07-28"

	// Diagnostics select discovery for the stateless era and ping for stateful
	// peers, including Tasks V1. Keep the boundary consistent with Gateway.
	modernProtocolVersion = statelessProtocolVersion

	// EraModern and EraLegacy are the values [Client.ProtocolEra] reports.
	EraModern = "modern"
	EraLegacy = "legacy"
)

// Transport and safety limits.
const (
	// defaultTimeout bounds a single request when [Options].Timeout is zero.
	defaultTimeout = 30 * time.Second
	// defaultClientName and defaultClientVersion identify this client when
	// [Options] leaves them empty.
	defaultClientName    = "mcp-platform-manager"
	defaultClientVersion = "0.1.0-go"
	// maxListPages caps cursor-following so a misbehaving server cannot spin
	// this client forever.
	maxListPages = 100
	// maxResponseBytes caps a single JSON response body.
	maxResponseBytes = 32 << 20
	// maxErrorBodyBytes caps how much of a failed response is quoted in an error.
	maxErrorBodyBytes = 4 << 10
	// mcpProtocolVersionHeader carries the negotiated protocol version.
	mcpProtocolVersionHeader = "MCP-Protocol-Version"
)

// Client is a Manager-side MCP client bound to one Gateway endpoint.
//
// A Client is safe for concurrent use by multiple goroutines. Create one with
// [Connect] and release its SDK session and idle connections with [Close].
type Client struct {
	httpClient *http.Client
	wire       *sdkSession
	// ownHTTP is true when this client created httpClient and may therefore
	// close its idle connections.
	ownHTTP bool

	closed atomic.Bool

	// Handshake results. They are written once by Connect and read-only after.
	serverInfo        *ServerInfo
	capabilities      map[string]any
	instructions      string
	negotiated        string
	supportedVersions []string
}

// Connect discovers the latest stateless protocol, falling back to the legacy
// initialize handshake, and returns a
// ready client. The caller must [Client.Close] it.
//
// endpoint is the Gateway's MCP route, either the aggregate "/mcp" or a
// per-server "/mcp/{serverId}". Legacy peers negotiate through initialize and
// receive notifications/initialized; stateless peers use per-request metadata.
func Connect(ctx context.Context, endpoint string, options Options) (*Client, error) {
	if strings.TrimSpace(endpoint) == "" {
		return nil, errors.New("mcpclient: endpoint is required")
	}

	timeout := options.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}

	client := &Client{}
	httpClient := options.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Transport: defaultTransport()}
		client.ownHTTP = true
	}
	// Copy the caller's client and headers; never mutate a shared transport.
	client.httpClient = gatewayHTTPClient(httpClient, options.Headers)
	wire, err := newSDKSession(ctx, endpoint, client.httpClient, timeout)
	if err != nil {
		return nil, err
	}
	client.wire = wire
	success := false
	defer func() {
		if !success {
			_ = client.Close()
		}
	}()

	name := options.ClientName
	if name == "" {
		name = defaultClientName
	}
	version := options.ClientVersion
	if version == "" {
		version = defaultClientVersion
	}

	if options.Capabilities == nil {
		options.Capabilities = map[string]any{}
	}
	if err := wire.setClientFrame(name, version, options.Capabilities); err != nil {
		return nil, err
	}
	if client.discoverStateless(ctx) {
		success = true
		return client, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	params := map[string]any{
		"protocolVersion": requestedProtocolVersion,
		"capabilities":    options.Capabilities,
		"clientInfo": map[string]any{
			"name":    name,
			"version": version,
		},
	}

	var result initializeResult
	if err := client.call(ctx, "initialize", params, &result); err != nil {
		return nil, err
	}
	if strings.TrimSpace(result.ProtocolVersion) == "" {
		return nil, errors.New("mcpclient: initialize: server did not return a protocolVersion")
	}

	client.negotiated = result.ProtocolVersion
	client.wire.setProtocolVersion(result.ProtocolVersion)
	client.capabilities = result.Capabilities
	client.instructions = result.Instructions
	if result.ServerInfo != nil {
		info := *result.ServerInfo
		client.serverInfo = &info
	} else {
		client.serverInfo = &ServerInfo{}
	}

	// notifications/initialized is fire-and-forget: a notification has no
	// JSON-RPC response, so a failure here must not fail the handshake.
	_ = client.notify(ctx, "notifications/initialized", nil)

	success = true
	return client, nil
}

// Close cancels in-flight calls, closes the SDK session (including its DELETE
// when stateful), and releases owned idle HTTP connections. It is idempotent;
// requests issued after Close fail.
func (c *Client) Close() error {
	if !c.closed.CompareAndSwap(false, true) {
		return nil
	}
	err := c.wire.Close()
	if c.ownHTTP {
		c.httpClient.CloseIdleConnections()
	}
	return err
}

// ServerInfo returns the server identity from discovery or initialization. The
// returned value is a copy.
func (c *Client) ServerInfo() *ServerInfo {
	if c.serverInfo == nil {
		return &ServerInfo{}
	}
	info := *c.serverInfo
	return &info
}

// Capabilities returns a shallow copy of the capability object from the
// initialize handshake. It is never nil.
func (c *Client) Capabilities() map[string]any {
	out := make(map[string]any, len(c.capabilities))
	for k, v := range c.capabilities {
		out[k] = v
	}
	return out
}

// Instructions returns the optional usage instructions from the initialize
// handshake.
func (c *Client) Instructions() string { return c.instructions }

// NegotiatedVersion returns the protocol version the server negotiated during
// the initialize handshake.
func (c *Client) NegotiatedVersion() string { return c.negotiated }

// SupportedVersions returns the versions advertised by modern discovery.
func (c *Client) SupportedVersions() []string {
	return append([]string{}, c.supportedVersions...)
}

// ProtocolEra reports "modern" when the server negotiated a version at or above
// the modern era, otherwise "legacy". Protocol versions are ISO-8601 dates, so
// they compare lexicographically. Stateless framing uses its own revision boundary.
func (c *Client) ProtocolEra() string {
	if c.negotiated >= modernProtocolVersion {
		return EraModern
	}
	return EraLegacy
}

// SupportsTools reports whether the server advertised the tools capability.
func (c *Client) SupportsTools() bool { return c.advertises("tools") }

// SupportsResources reports whether the server advertised the resources
// capability.
func (c *Client) SupportsResources() bool { return c.advertises("resources") }

// SupportsPrompts reports whether the server advertised the prompts capability.
func (c *Client) SupportsPrompts() bool { return c.advertises("prompts") }

// advertises reports whether a capability key is present and non-null, matching
// the Node.js client's Boolean(capabilities[key]).
func (c *Client) advertises(name string) bool {
	v, ok := c.capabilities[name]
	return ok && v != nil
}

// initializeResult is the initialize handshake result.
type initializeResult struct {
	ProtocolVersion string         `json:"protocolVersion"`
	Capabilities    map[string]any `json:"capabilities"`
	ServerInfo      *ServerInfo    `json:"serverInfo"`
	Instructions    string         `json:"instructions"`
}
