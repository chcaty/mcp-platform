package mcpclient

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
)

type rpcMethodKey struct{}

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
	response, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	// DELETE session cleanup is interpreted by the SDK (e.g. HTTP 405 is allowed).
	if req.Method != http.MethodDelete && (response.StatusCode < 200 || response.StatusCode > 299) {
		defer response.Body.Close()
		method, _ := req.Context().Value(rpcMethodKey{}).(string)
		return nil, &HTTPError{Method: method, StatusCode: response.StatusCode, Status: response.Status, Body: readSnippet(response.Body)}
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
