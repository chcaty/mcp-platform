package registry

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// exchange isolates the SDK logical connection per request. Upstream ids are
// intentionally preserved and may collide across simultaneous clients, so they
// cannot share an id-indexed dispatcher. TCP connections still use the registry's
// shared HTTP/2 pool. Replica session ownership stays with podConn, not this
// temporary connection: closing a request must never DELETE a shared session.
//
// It is a Registry method because the per-request timeout is one registry knob
// (MCP_REQUEST_TIMEOUT_MS): every forwarded call lands here, so unlike the Node
// Gateway there is no second call path that could keep its own bound.
func (r *Registry) exchange(ctx context.Context, conn *podConn, config RouteConfig, method string, params any, id any, toolSchema ...map[string]any) (json.RawMessage, error) {
	if protocol := conn.protocolSnapshot(); protocol != nil && protocol.Era == eraModern {
		framed, _ := params.(map[string]any)
		meta, _ := framed["_meta"].(map[string]any)
		if meta["io.modelcontextprotocol/protocolVersion"] == nil {
			params = frameParams(params, protocol.NegotiatedVersion, false)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, r.requestTimeoutOrDefault())
	finish, err := conn.beginExchange(cancel)
	if err != nil {
		cancel()
		return nil, err
	}
	defer finish()
	client := *conn.client
	transport := &downstreamTransport{base: conn.client.Transport, conn: conn, config: config, method: method, params: params, id: id}
	if len(toolSchema) != 0 {
		transport.toolSchema = toolSchema[0]
	}
	client.Transport = transport
	wire, err := (&mcp.StreamableClientTransport{
		Endpoint: conn.url, HTTPClient: &client, DisableStandaloneSSE: true, MaxRetries: -1, MaxEventSize: responseLimit(method),
	}).Connect(ctx)
	if err != nil {
		cancel()
		return nil, err
	}
	defer func() { cancel(); _ = wire.Close() }()
	rawParams, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	if params == nil {
		rawParams = nil
	}
	request := &jsonrpc.Request{Method: method, Params: rawParams}
	if id != nil {
		// JSON normalizes all numeric id types, including int used by internal probes.
		rawID, err := json.Marshal(id)
		if err != nil {
			return nil, err
		}
		var value any
		if err := json.Unmarshal(rawID, &value); err != nil {
			return nil, err
		}
		request.ID, err = jsonrpc.MakeID(value)
		if err != nil {
			return nil, err
		}
	}
	if err := wire.Write(ctx, request); err != nil {
		return nil, err
	}
	if !request.IsCall() {
		return nil, nil
	}
	for {
		message, err := wire.Read(ctx)
		if err != nil {
			return nil, fmt.Errorf("downstream %s: %w", method, err)
		}
		response, ok := message.(*jsonrpc.Response)
		if !ok || !jsonRPCIDsEqual(response.ID.Raw(), id) {
			continue
		}
		if response.Error != nil {
			var rpcErr *jsonrpc.Error
			if errors.As(response.Error, &rpcErr) {
				return nil, &RPCError{Code: int(rpcErr.Code), Message: rpcErr.Message, Data: rpcErr.Data}
			}
			return nil, response.Error
		}
		return response.Result, nil
	}
}

type downstreamTransport struct {
	base       http.RoundTripper
	conn       *podConn
	config     RouteConfig
	method     string
	params     any
	id         any
	toolSchema map[string]any
}

func (t *downstreamTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	if err := setDownstreamHeaders(req, t.config); err != nil {
		return nil, err
	}
	protocolVersion := ""
	if protocol := t.conn.protocolSnapshot(); protocol != nil {
		protocolVersion = protocol.NegotiatedVersion
	}
	if t.method == "server/discover" {
		protocolVersion = modernProtocolVersion
	}
	params, _ := t.params.(map[string]any)
	session, err := t.conn.requestSession(req.Context(), t.method)
	if err != nil {
		return nil, err
	}
	setProtocolHeaders(req, t.method, params, protocolVersion, session, t.toolSchema)
	response, err := t.followRedirects(req)
	if err != nil {
		return nil, err
	}
	if t.method == "initialize" && response.StatusCode >= 200 && response.StatusCode < 300 {
		t.conn.rememberSession(response.Header.Get("Mcp-Session-Id"))
	}
	response.Header = response.Header.Clone()
	response.Header.Del("Mcp-Session-Id")
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		defer response.Body.Close()
		if response.StatusCode == http.StatusNotFound && req.Header.Get("Mcp-Session-Id") != "" {
			return nil, &SessionExpiredError{SessionID: req.Header.Get("Mcp-Session-Id")}
		}
		limit := int64(500)
		rpcStatus := response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusNotFound
		if rpcStatus {
			limit = maxHTTPRPCErrorBytes + 1
		}
		body, readErr := io.ReadAll(io.LimitReader(response.Body, limit))
		if rpcStatus && readErr == nil && len(body) <= maxHTTPRPCErrorBytes {
			if rpcErr := decodeHTTPRPCError(body, t.id); rpcErr != nil {
				return nil, rpcErr
			}
		}
		return nil, fmt.Errorf("MCP server %s returned HTTP %d%s", serverIDOf(t.config), response.StatusCode, truncatedDetail(body))
	}
	// Existing peers sometimes forget the SSE Content-Type; preserve this
	// compatibility while delegating event framing (including CRLF) to the SDK.
	reader := bufio.NewReader(response.Body)
	if head, _ := reader.Peek(5); bytes.HasPrefix(head, []byte("data:")) || bytes.HasPrefix(head, []byte("event")) {
		response.Header.Set("Content-Type", "text/event-stream")
	}
	var body io.Reader = reader
	mediaType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if mediaType != "text/event-stream" {
		body = &boundedReader{reader: reader, remaining: int64(responseLimit(t.method))}
	}
	response.Body = &sdkResponseBody{Reader: body, Closer: response.Body}
	return response, nil
}

// Ordinary errors use the modern transport's HTTP 400/404 statuses. Decode
// only a complete, bounded response for this exact call; an HTTP proxy's page
// or a different JSON-RPC ID must remain a transport failure.
func decodeHTTPRPCError(body []byte, id any) *RPCError {
	if id == nil {
		return nil
	}
	message, err := jsonrpc.DecodeMessage(body)
	if err != nil {
		return nil
	}
	response, ok := message.(*jsonrpc.Response)
	if !ok || !jsonRPCIDsEqual(response.ID.Raw(), id) {
		return nil
	}
	var rpcErr *jsonrpc.Error
	if !errors.As(response.Error, &rpcErr) {
		return nil
	}
	return &RPCError{Code: int(rpcErr.Code), Message: rpcErr.Message, Data: rpcErr.Data}
}

type sdkResponseBody struct {
	io.Reader
	io.Closer
}

const (
	// Error metadata may exceed the short diagnostic snippet, but cannot make
	// every failed request buffer an unbounded document.
	maxHTTPRPCErrorBytes = 64 << 10
	// maxDownstreamRedirects bounds the hop count so a redirect loop cannot pin a
	// request until its context deadline.
	maxDownstreamRedirects = 5
	// A redirect body exists only to be discarded; it is capped so a downstream
	// server cannot make the Gateway buffer an unbounded error page per hop.
	redirectBodyLimit = 4 << 10
)

// isReplayableRedirect reports whether a status is a redirect that preserves both
// the method and the body. 301/302/303 are deliberately excluded: 303 rewrites the
// method to GET, and Go's own client downgrades 301/302 the same way, which would
// silently turn a JSON-RPC POST into a GET.
func isReplayableRedirect(status int) bool {
	return status == http.StatusTemporaryRedirect || status == http.StatusPermanentRedirect
}

// followRedirects runs the base round trip and retries replayable redirects.
//
// This transport is the http.Client's RoundTripper, so returning an error for a
// 307 stops net/http from following it at all. Starlette serves `Mount("/mcp")`
// children through a 307 to `/mcp/` — the MCP Python SDK's streamable_http_app
// registers exactly that way — so a server that declares `mcpPath: /mcp` but
// answers the bare path with a redirect could never complete a handshake. The
// redirect is followed here, where the request is still ours to replay.
func (t *downstreamTransport) followRedirects(req *http.Request) (*http.Response, error) {
	current := req
	for redirects := 0; ; redirects++ {
		response, err := t.base.RoundTrip(current)
		if err != nil {
			return nil, err
		}
		if !isReplayableRedirect(response.StatusCode) || redirects >= maxDownstreamRedirects {
			return response, nil
		}
		target, ok := sameEndpointRedirect(current.URL, response.Header.Get("Location"))
		if !ok {
			return response, nil
		}
		body, ok := replayBody(current)
		if !ok {
			// Nothing to re-send: leave the response for the caller to report.
			return response, nil
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, redirectBodyLimit))
		_ = response.Body.Close()
		next := current.Clone(current.Context())
		next.URL = target
		next.Body = body
		current = next
	}
}

// replayBody returns a second reader for the request body. The SDK builds its
// POSTs from a bytes.Reader, so GetBody is set and the JSON-RPC payload can be
// sent again; a body that cannot be replayed is reported as such rather than
// being forwarded twice.
func replayBody(req *http.Request) (io.ReadCloser, bool) {
	if req.GetBody != nil {
		body, err := req.GetBody()
		if err != nil {
			return nil, false
		}
		return body, true
	}
	if req.Body == nil || req.Body == http.NoBody {
		return nil, true
	}
	return nil, false
}

// sameEndpointRedirect resolves Location against the request URL and accepts it
// only when scheme and host are unchanged. Cross-host locations are refused
// because request headers carry the internal service token: following one would
// hand that credential to whatever host the downstream server names.
func sameEndpointRedirect(from *url.URL, location string) (*url.URL, bool) {
	if location == "" {
		return nil, false
	}
	parsed, err := url.Parse(location)
	if err != nil {
		return nil, false
	}
	target := from.ResolveReference(parsed)
	if !strings.EqualFold(target.Scheme, from.Scheme) || !strings.EqualFold(target.Host, from.Host) {
		return nil, false
	}
	return target, true
}

func responseLimit(method string) int {
	if method == "initialize" {
		return 1 << 20
	}
	return 32 << 20
}

// boundedReader detects an oversized JSON body instead of silently truncating it.
type boundedReader struct {
	reader    io.Reader
	remaining int64
}

func (r *boundedReader) Read(dst []byte) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	if r.remaining == 0 {
		var probe [1]byte
		n, err := r.reader.Read(probe[:])
		if n > 0 {
			return 0, errors.New("downstream JSON response exceeds size limit")
		}
		return 0, err
	}
	if int64(len(dst)) > r.remaining {
		dst = dst[:r.remaining]
	}
	n, err := r.reader.Read(dst)
	r.remaining -= int64(n)
	return n, err
}
