package mcpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// Ping sends an MCP ping request.
func (c *Client) Ping(ctx context.Context) error {
	return c.call(ctx, "ping", nil, nil)
}

// Discover sends `server/discover`, the modern-era liveness probe.
//
// It mirrors `client.discover()` in the TypeScript SDK: a peer that negotiated
// the modern protocol advertises itself through `server/discover`, and `ping` is
// not the probe for it.
func (c *Client) Discover(ctx context.Context) error {
	_, err := c.callObject(ctx, "server/discover", map[string]any{})
	return err
}

// ListTools returns every tool the server exposes, following pagination cursors
// until the list is exhausted. When the server does not advertise the tools
// capability it returns an empty, non-nil list.
func (c *Client) ListTools(ctx context.Context) (ListResult[Tool], error) {
	if !c.SupportsTools() {
		return ListResult[Tool]{Items: []Tool{}}, nil
	}
	return listAll[Tool](ctx, c, "tools/list", "tools")
}

// ListResources returns every resource the server exposes, following pagination
// cursors until the list is exhausted. When the server does not advertise the
// resources capability it returns an empty, non-nil list.
func (c *Client) ListResources(ctx context.Context) (ListResult[Resource], error) {
	if !c.SupportsResources() {
		return ListResult[Resource]{Items: []Resource{}}, nil
	}
	return listAll[Resource](ctx, c, "resources/list", "resources")
}

// ListResourceTemplates follows every page of the standard template listing.
func (c *Client) ListResourceTemplates(ctx context.Context) (ListResult[ResourceTemplate], error) {
	if !c.SupportsResources() {
		return ListResult[ResourceTemplate]{Items: []ResourceTemplate{}}, nil
	}
	return listAll[ResourceTemplate](ctx, c, "resources/templates/list", "resourceTemplates")
}

// ListPrompts returns every prompt the server exposes, following pagination
// cursors until the list is exhausted. When the server does not advertise the
// prompts capability it returns an empty, non-nil list.
func (c *Client) ListPrompts(ctx context.Context) (ListResult[Prompt], error) {
	if !c.SupportsPrompts() {
		return ListResult[Prompt]{Items: []Prompt{}}, nil
	}
	return listAll[Prompt](ctx, c, "prompts/list", "prompts")
}

// CallTool invokes a tool and returns the raw result object (content,
// structuredContent, isError).
func (c *Client) CallTool(ctx context.Context, name string, arguments map[string]any) (map[string]any, error) {
	return c.CallToolWithMeta(ctx, name, arguments, nil)
}

// CallToolWithMeta preserves the caller's extension metadata.
func (c *Client) CallToolWithMeta(ctx context.Context, name string, arguments map[string]any, meta map[string]any) (map[string]any, error) {
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("mcpclient: tools/call: tool name is required")
	}
	if arguments == nil {
		arguments = map[string]any{}
	}
	return c.callObject(ctx, "tools/call", paramsWithMeta(map[string]any{
		"name":      name,
		"arguments": arguments,
	}, meta))
}

// ReadResource reads one resource and returns the raw result object (contents).
func (c *Client) ReadResource(ctx context.Context, uri string) (map[string]any, error) {
	return c.ReadResourceWithMeta(ctx, uri, nil)
}

// ReadResourceWithMeta preserves the caller's extension metadata.
func (c *Client) ReadResourceWithMeta(ctx context.Context, uri string, meta map[string]any) (map[string]any, error) {
	if strings.TrimSpace(uri) == "" {
		return nil, errors.New("mcpclient: resources/read: uri is required")
	}
	return c.callObject(ctx, "resources/read", paramsWithMeta(map[string]any{"uri": uri}, meta))
}

// GetPrompt resolves a prompt and returns the raw result object (description,
// messages).
func (c *Client) GetPrompt(ctx context.Context, name string, arguments map[string]any) (map[string]any, error) {
	return c.GetPromptWithMeta(ctx, name, arguments, nil)
}

// GetPromptWithMeta preserves the caller's extension metadata.
func (c *Client) GetPromptWithMeta(ctx context.Context, name string, arguments map[string]any, meta map[string]any) (map[string]any, error) {
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("mcpclient: prompts/get: prompt name is required")
	}
	if arguments == nil {
		arguments = map[string]any{}
	}
	return c.callObject(ctx, "prompts/get", paramsWithMeta(map[string]any{
		"name":      name,
		"arguments": arguments,
	}, meta))
}

func paramsWithMeta(params map[string]any, meta map[string]any) map[string]any {
	if meta != nil {
		params["_meta"] = meta
	}
	return params
}

// initializeResult is the initialize handshake result.
type initializeResult struct {
	ProtocolVersion string         `json:"protocolVersion"`
	Capabilities    map[string]any `json:"capabilities"`
	ServerInfo      *ServerInfo    `json:"serverInfo"`
	Instructions    string         `json:"instructions"`
}

// call sends a request and decodes its result into out. A nil out skips
// decoding. A JSON-RPC error becomes an [RPCError]; a non-2xx HTTP status
// becomes an [HTTPError].
func (c *Client) call(ctx context.Context, method string, params any, out any) error {
	raw, err := c.roundTrip(ctx, method, params)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if err := json.Unmarshal(trimmed, out); err != nil {
		return fmt.Errorf("mcpclient: %s: decode result: %w", method, err)
	}
	return nil
}

// callObject sends a request and returns its result as an object. A null result
// yields an empty, non-nil map.
func (c *Client) callObject(ctx context.Context, method string, params any) (map[string]any, error) {
	raw, err := c.roundTrip(ctx, method, params)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return out, nil
	}
	if err := json.Unmarshal(trimmed, &out); err != nil {
		return nil, fmt.Errorf("mcpclient: %s: decode result: %w", method, err)
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}
