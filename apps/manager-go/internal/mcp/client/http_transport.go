package client

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

type rpcMethodKey struct{}
type rpcTaskIDKey struct{}

func withRPCMethod(ctx context.Context, method string) context.Context {
	return context.WithValue(ctx, rpcMethodKey{}, method)
}

// gatewayTransport preserves Manager-specific authentication, bounded responses
// and HTTPError while leaving the MCP wire transport to the official SDK.
type gatewayTransport struct {
	base    http.RoundTripper
	headers map[string]string
	version atomic.Value
}

func gatewayHTTPClient(base *http.Client, headers map[string]string) *http.Client {
	clone := *base
	transport := base.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	gateway := &gatewayTransport{base: transport, headers: make(map[string]string, len(headers))}
	for key, value := range headers {
		gateway.headers[key] = value
	}
	clone.Transport = gateway
	return &clone
}

func (t *gatewayTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	if version, ok := t.version.Load().(string); ok {
		req.Header.Set(mcpProtocolVersionHeader, version)
	}
	for key, value := range t.headers {
		req.Header.Set(key, value)
	}
	if version, ok := t.version.Load().(string); ok && version >= statelessProtocolVersion {
		if taskID, ok := req.Context().Value(rpcTaskIDKey{}).(string); ok {
			req.Header.Set("Mcp-Name", taskID)
		}
	}
	response, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	// DELETE session cleanup is interpreted by the SDK (e.g. HTTP 405 is allowed).
	if req.Method != http.MethodDelete && (response.StatusCode < 200 || response.StatusCode > 299) {
		defer response.Body.Close()
		method, _ := req.Context().Value(rpcMethodKey{}).(string)
		httpErr := &HTTPError{Method: method, StatusCode: response.StatusCode, Status: response.Status}
		if response.StatusCode != http.StatusBadRequest && response.StatusCode != http.StatusNotFound {
			// In particular, preserve 401/403 as HTTP authentication failures.
			httpErr.Body = readSnippet(response.Body)
			return nil, httpErr
		}
		body, readErr := io.ReadAll(io.LimitReader(response.Body, maxHTTPRPCErrorBytes+1))
		httpErr.Body = readSnippet(bytes.NewReader(body))
		if readErr == nil && len(body) <= maxHTTPRPCErrorBytes {
			httpErr.RPC = decodeHTTPRPCError(req, body)
		}
		return nil, httpErr
	}
	reader := bufio.NewReader(response.Body)
	// Keep compatibility with peers that emit SSE without its Content-Type.
	if head, _ := reader.Peek(len("data:")); bytes.HasPrefix(head, []byte("data:")) {
		response.Header = response.Header.Clone()
		response.Header.Set("Content-Type", "text/event-stream")
	}
	body := &readerBody{Reader: reader, Closer: response.Body}
	if strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "text/event-stream") {
		response.Body = body // SDK MaxEventSize bounds frames, not a long-lived stream.
	} else {
		response.Body = &boundedBody{body: body, remaining: maxResponseBytes}
	}
	return response, nil
}

const maxHTTPRPCErrorBytes = 64 << 10

// Decode a response only when its ID matches this HTTP request. The SDK's
// replay reader lets us inspect the original wire ID without consuming its body
// or issuing another network request. A non-replayable request fails closed.
func decodeHTTPRPCError(req *http.Request, body []byte) *RPCError {
	if req.Method != http.MethodPost || req.GetBody == nil {
		return nil
	}
	message, err := jsonrpc.DecodeMessage(body)
	if err != nil {
		return nil
	}
	response, ok := message.(*jsonrpc.Response)
	if !ok {
		return nil
	}
	var rpcErr *jsonrpc.Error
	if !errors.As(response.Error, &rpcErr) {
		return nil
	}
	original, err := req.GetBody()
	if err != nil {
		return nil
	}
	defer original.Close()
	requestBody, err := io.ReadAll(io.LimitReader(original, maxResponseBytes+1))
	if err != nil || len(requestBody) > maxResponseBytes {
		return nil
	}
	requestMessage, err := jsonrpc.DecodeMessage(requestBody)
	if err != nil {
		return nil
	}
	request, ok := requestMessage.(*jsonrpc.Request)
	if !ok || !request.IsCall() || request.ID != response.ID {
		return nil
	}
	return &RPCError{Code: int(rpcErr.Code), Message: rpcErr.Message, Data: rpcErr.Data}
}

func (t *gatewayTransport) CloseIdleConnections() {
	if closer, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

type readerBody struct {
	io.Reader
	io.Closer
}

type boundedBody struct {
	body      io.ReadCloser
	remaining int64
}

func (b *boundedBody) Read(dst []byte) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	if b.remaining == 0 {
		var probe [1]byte
		n, err := b.body.Read(probe[:])
		if n > 0 {
			return 0, fmt.Errorf("MCP response exceeds %d bytes", maxResponseBytes)
		}
		return 0, err
	}
	if int64(len(dst)) > b.remaining {
		dst = dst[:b.remaining]
	}
	n, err := b.body.Read(dst)
	b.remaining -= int64(n)
	return n, err
}

func (b *boundedBody) Close() error { return b.body.Close() }
