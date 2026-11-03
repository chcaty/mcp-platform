package registry

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestModernHTTPRPCErrorPreservesCodeAndData(t *testing.T) {
	data := json.RawMessage(`{"requiredCapabilities":{"extensions":{"io.modelcontextprotocol/tasks":{}}},"exact":9007199254740993,"detail":"` + strings.Repeat("x", 6000) + `"}`)
	var calls, status atomic.Int32
	server := mcp.NewServer(&mcp.Implementation{Name: "modern-errors", Version: "1"}, &mcp.ServerOptions{Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}}})
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
			if method == "tools/call" {
				calls.Add(1)
				return nil, &jsonrpc.Error{Code: -32021, Message: "Tasks capability is required", Data: data}
			}
			return next(ctx, method, request)
		}
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, r)
		if r.Header.Get("Mcp-Method") == "tools/call" {
			status.Store(int32(response.Code))
		}
		for key, values := range response.Header() {
			w.Header()[key] = values
		}
		w.WriteHeader(response.Code)
		_, _ = w.Write(response.Body.Bytes())
	}))
	t.Cleanup(peer.Close)
	registry := New()
	t.Cleanup(registry.CloseAll)
	if err := registry.Reload(t.Context(), "modern", RouteConfig{URL: peer.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	_, err := registry.RawRequest(t.Context(), "modern", "", "tools/call", map[string]any{"name": "reject"}, "upstream-error")
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != -32021 || rpcErr.Message != "Tasks capability is required" || string(rpcErr.Data) != string(data) {
		t.Fatalf("HTTP RPC error lost code/message/raw data: %T %v", err, err)
	}
	if status.Load() != http.StatusBadRequest || calls.Load() != 1 {
		t.Fatalf("status=%d calls=%d; expected one modern HTTP400", status.Load(), calls.Load())
	}
}

type errorResponseRoundTripper func(*http.Request) (*http.Response, error)

func (f errorResponseRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type trackedErrorBody struct {
	io.Reader
	read   int
	closed bool
}

func (b *trackedErrorBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	b.read += n
	return n, err
}
func (b *trackedErrorBody) Close() error { b.closed = true; return nil }

func TestHTTPErrorRequiresBoundedMatchingRPCResponse(t *testing.T) {
	const valid = `{"jsonrpc":"2.0","id":7,"error":{"code":-32602,"message":"invalid input","data":{"exact":9007199254740993}}}`
	for _, test := range []struct {
		name    string
		status  int
		body    string
		wantRPC bool
	}{
		{"bad request", 400, valid, true},
		{"not found", 404, valid, true},
		{"different ID", 400, strings.Replace(valid, `"id":7`, `"id":8`, 1), false},
		{"different ID type", 400, strings.Replace(valid, `"id":7`, `"id":"7"`, 1), false},
		{"null ID", 400, strings.Replace(valid, `"id":7`, `"id":null`, 1), false},
		{"non JSON", 400, "<html>bad request</html>", false},
		{"result not error", 400, `{"jsonrpc":"2.0","id":7,"result":{}}`, false},
		{"too large", 400, strings.Replace(valid, "invalid input", strings.Repeat("x", maxHTTPRPCErrorBytes), 1), false},
		{"internal HTTP failure", 500, valid, false},
		{"authentication", 401, valid, false},
		{"authorization", 403, valid, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := &trackedErrorBody{Reader: strings.NewReader(test.body)}
			calls := 0
			transport := &downstreamTransport{
				base: errorResponseRoundTripper(func(*http.Request) (*http.Response, error) {
					calls++
					return &http.Response{StatusCode: test.status, Header: make(http.Header), Body: body}, nil
				}),
				conn:   &podConn{protocol: &contracts.McpProtocolDiagnostics{Era: eraModern, NegotiatedVersion: modernProtocolVersion}},
				method: "tools/call", id: 7,
			}
			request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://downstream/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{}}`))
			if err != nil {
				t.Fatal(err)
			}
			_, err = transport.RoundTrip(request)
			var rpcErr *RPCError
			if errors.As(err, &rpcErr) != test.wantRPC {
				t.Fatalf("structured RPC=%v want=%v: %v", rpcErr, test.wantRPC, err)
			}
			if test.wantRPC && (rpcErr.Code != -32602 || string(rpcErr.Data) != `{"exact":9007199254740993}`) {
				t.Fatalf("RPC error changed: %+v", rpcErr)
			}
			if err == nil || !test.wantRPC && (!strings.Contains(err.Error(), "HTTP ") || len(err.Error()) > 750) {
				t.Fatalf("HTTP error was not bounded: %v", err)
			}
			if calls != 1 || !body.closed || body.read > maxHTTPRPCErrorBytes+1 {
				t.Fatalf("calls=%d closed=%v read=%d", calls, body.closed, body.read)
			}
		})
	}
}

func TestLegacySession404TakesPriorityOverRPCBody(t *testing.T) {
	body := &trackedErrorBody{Reader: strings.NewReader(`{"jsonrpc":"2.0","id":7,"error":{"code":-32601,"message":"unknown task"}}`)}
	transport := &downstreamTransport{
		base: errorResponseRoundTripper(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 404, Header: make(http.Header), Body: body}, nil
		}),
		conn: &podConn{sessionIDValue: "expired-session"}, method: "tasks/get", id: 7,
	}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://downstream/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"tasks/get","params":{"taskId":"task"}}`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = transport.RoundTrip(request)
	var sessionErr *SessionExpiredError
	var rpcErr *RPCError
	if !errors.As(err, &sessionErr) || sessionErr.SessionID != "expired-session" || errors.As(err, &rpcErr) {
		t.Fatalf("session expiration lost precedence: %v", err)
	}
	if !body.closed || body.read != 0 {
		t.Fatalf("legacy 404 body read=%d closed=%v", body.read, body.closed)
	}
}
