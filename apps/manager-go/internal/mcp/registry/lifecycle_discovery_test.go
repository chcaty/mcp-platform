package registry

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
)

func TestReloadRetriesIncompleteCapabilities(t *testing.T) {
	for _, failedMethod := range []string{"tools/list", "resources/list", "resources/templates/list", "prompts/list"} {
		t.Run(failedMethod, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				var rpc struct {
					ID     json.RawMessage
					Method string
				}
				if err := json.NewDecoder(request.Body).Decode(&rpc); err != nil {
					t.Error(err)
					return
				}
				if rpc.Method == "notifications/initialized" {
					w.WriteHeader(http.StatusAccepted)
					return
				}
				response := map[string]any{"jsonrpc": "2.0", "id": rpc.ID}
				if rpc.Method == "server/discover" || rpc.Method == failedMethod && calls.Add(1) == 1 {
					response["error"] = map[string]any{"code": -32601, "message": "temporarily unavailable"}
				} else {
					switch rpc.Method {
					case "initialize":
						response["result"] = map[string]any{
							"protocolVersion": "2025-03-26", "serverInfo": map[string]any{"name": "gateway", "version": "1"},
							"capabilities": map[string]any{"tools": map[string]any{}, "resources": map[string]any{}, "prompts": map[string]any{}},
						}
					case "tools/list":
						response["result"] = map[string]any{"tools": []any{map[string]any{"name": "tool", "inputSchema": map[string]any{"type": "object"}}}}
					case "resources/list":
						response["result"] = map[string]any{"resources": []any{map[string]any{"name": "resource", "uri": "test://resource"}}}
					case "resources/templates/list":
						response["result"] = map[string]any{"resourceTemplates": []any{map[string]any{"name": "template", "uriTemplate": "test://{id}"}}}
					case "prompts/list":
						response["result"] = map[string]any{"prompts": []any{map[string]any{"name": "prompt"}}}
					}
				}
				writeJSONBody(w, http.StatusOK, response)
			}))
			defer server.Close()
			r := New(Options{GatewayBaseURL: server.URL, ReconnectBackoff: []time.Duration{10 * time.Millisecond}})
			defer r.CloseAll(context.Background())
			recovered := make(chan struct{}, 1)
			r.Subscribe(func() {
				if snapshot, ok := r.Get("route"); ok && snapshot.Status == mcpstate.ServerConnected {
					recovered <- struct{}{}
				}
			})
			snapshot, err := r.Reload(t.Context(), "route", contracts.McpServerConfig{Enabled: true, Transport: "http"})
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.Status != mcpstate.ServerError || !strings.Contains(snapshot.Error, failedMethod) {
				t.Fatalf("partial capability discovery was reported as complete: %+v", snapshot)
			}
			counts := map[string]int{
				"tools/list": len(snapshot.Tools), "resources/list": len(snapshot.Resources),
				"resources/templates/list": len(snapshot.ResourceTemplates), "prompts/list": len(snapshot.Prompts),
			}
			for method, count := range counts {
				if method != failedMethod && count != 1 {
					t.Errorf("successful %s inventory lost: %d", method, count)
				}
			}
			waitShutdownSignal(t, recovered, "capability re-probe recovery")
			snapshot, _ = r.Get("route")
			if snapshot.Error != "" || len(snapshot.Tools) != 1 || len(snapshot.Resources) != 1 || len(snapshot.ResourceTemplates) != 1 || len(snapshot.Prompts) != 1 {
				t.Fatalf("incomplete snapshot after retry: %+v", snapshot)
			}
		})
	}
}

func TestReloadCallerTimeoutKeepsUnreachableRouteVisible(t *testing.T) {
	entered := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		_, _ = io.Copy(io.Discard, request.Body)
		close(entered)
		<-request.Context().Done()
	}))
	defer server.Close()
	r := New(Options{GatewayBaseURL: server.URL, ReconnectBackoff: []time.Duration{time.Hour}})
	defer r.CloseAll(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := r.Reload(ctx, "route", contracts.McpServerConfig{Enabled: true, Transport: "http"})
		done <- err
	}()
	waitShutdownSignal(t, entered, "capability connection")
	cancel()
	if err := waitShutdownError(t, done); err != nil {
		t.Fatal(err)
	}
	snapshot, ok := r.Get("route")
	if !ok || snapshot.Status != mcpstate.ServerError || snapshot.Error == "" {
		t.Fatalf("caller timeout removed unreachable route: %+v", snapshot)
	}
}
