package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestModernHTTPErrorKeepsHTTPStatusAndRPCData(t *testing.T) {
	data := json.RawMessage(`{"requiredCapabilities":{"extensions":{"io.modelcontextprotocol/tasks":{}}},"exact":9007199254740993,"detail":"` + strings.Repeat("x", 6000) + `"}`)
	var calls atomic.Int32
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
	peer := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))
	t.Cleanup(peer.Close)
	client, err := Connect(t.Context(), peer.URL, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	_, err = client.RawRequest(t.Context(), "tools/call", map[string]any{"name": "reject"})
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusBadRequest {
		t.Fatalf("HTTP status lost: %T %v", err, err)
	}
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != -32021 || rpcErr.Message != "Tasks capability is required" || string(rpcErr.Data) != string(data) {
		t.Fatalf("RPC code/message/raw data lost: %T %v", err, err)
	}
	if len(httpErr.Body) > maxErrorBodyBytes || calls.Load() != 1 {
		t.Fatalf("unbounded snippet or replay: body=%d calls=%d", len(httpErr.Body), calls.Load())
	}
}

func TestModernTasksUseTaskRoutingHeaders(t *testing.T) {
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				TaskID string `json:"taskId"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		if request.Method == "server/discover" {
			writeJSONRPC(w, request.ID, map[string]any{"resultType": "complete", "supportedVersions": []string{statelessProtocolVersion}, "capabilities": map[string]any{}})
			return
		}
		if r.Header.Get("Mcp-Protocol-Version") != statelessProtocolVersion || r.Header.Get("Mcp-Method") != request.Method ||
			r.Header.Get("Mcp-Name") != request.Params.TaskID {
			writeJSONRPCError(w, request.ID, -32020, "Tasks routing headers do not match the request")
			return
		}
		if r.Header.Get("Authorization") != "Bearer user" {
			t.Error("authentication header was lost")
		}
		writeJSONRPC(w, request.ID, map[string]any{"resultType": "complete"})
	}))
	t.Cleanup(peer.Close)
	client, err := Connect(t.Context(), peer.URL, Options{Headers: map[string]string{"Authorization": "Bearer user"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	for _, method := range []string{"tasks/get", "tasks/update", "tasks/cancel"} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()
			if _, err := client.RawRequest(t.Context(), method, map[string]any{"taskId": method + "/task", "inputResponses": map[string]any{}}); err != nil {
				t.Fatal(err)
			}
		})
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

func TestHTTPErrorRPCDecodeRequiresMatchingBoundedResponse(t *testing.T) {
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
			transport := &gatewayTransport{base: errorResponseRoundTripper(func(*http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: test.status, Status: fmt.Sprintf("%d %s", test.status, http.StatusText(test.status)), Header: http.Header{"WWW-Authenticate": {`Bearer error="insufficient_scope"`}}, Body: body}, nil
			})}
			request, err := http.NewRequestWithContext(withRPCMethod(t.Context(), "tools/call"), http.MethodPost, "http://gateway/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{}}`))
			if err != nil {
				t.Fatal(err)
			}
			_, err = transport.RoundTrip(request)
			var httpErr *HTTPError
			if !errors.As(err, &httpErr) || httpErr.StatusCode != test.status || httpErr.Method != "tools/call" {
				t.Fatalf("HTTP status/method lost: %v", err)
			}
			var rpcErr *RPCError
			if errors.As(err, &rpcErr) != test.wantRPC {
				t.Fatalf("structured RPC=%v want=%v: %v", rpcErr, test.wantRPC, err)
			}
			if test.wantRPC && (rpcErr.Code != -32602 || string(rpcErr.Data) != `{"exact":9007199254740993}`) {
				t.Fatalf("RPC error changed: %+v", rpcErr)
			}
			if calls != 1 || !body.closed || body.read > maxHTTPRPCErrorBytes+1 || len(httpErr.Body) > maxErrorBodyBytes {
				t.Fatalf("calls=%d closed=%v read=%d snippet=%d", calls, body.closed, body.read, len(httpErr.Body))
			}
		})
	}
}
