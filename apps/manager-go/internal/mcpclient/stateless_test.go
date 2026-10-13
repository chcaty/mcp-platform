package mcpclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type futureParams struct {
	mcp.ParamsBase
	Value json.Number `json:"value"`
}

type futureResult struct {
	mcp.ResultBase
	ResultType string         `json:"resultType"`
	Value      json.Number    `json:"value"`
	Vendor     map[string]any `json:"vendor"`
}

func TestManagerConnectsToCurrentSDKServer(t *testing.T) {
	t.Parallel()
	var initialized atomic.Int32
	var calls atomic.Int32
	server := mcp.NewServer(&mcp.Implementation{Name: "current-peer", Version: "2"}, &mcp.ServerOptions{
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}, Extensions: map[string]any{"vendor/future": map[string]any{"version": 7}}},
	})
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
			if method == "initialize" || method == "notifications/initialized" {
				initialized.Add(1)
			}
			return next(ctx, method, request)
		}
	})
	if err := mcp.AddReceivingCustomMethod(server, "vendor/future", func(_ context.Context, _ *mcp.ServerSession, params *futureParams) (*futureResult, error) {
		meta := params.GetMeta()
		if meta[mcp.MetaKeyProtocolVersion] != statelessProtocolVersion || meta["vendor/trace"] != "kept" {
			t.Errorf("request metadata was lost: %#v", meta)
		}
		caps, _ := meta[mcp.MetaKeyClientCapabilities].(map[string]any)
		extensions, _ := caps["extensions"].(map[string]any)
		if _, declared := extensions["io.modelcontextprotocol/tasks"]; declared {
			t.Error("Tasks was implicitly advertised")
		}
		calls.Add(1)
		return &futureResult{ResultType: "complete", Value: params.Value, Vendor: map[string]any{"kept": true}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Mcp-Protocol-Version") != statelessProtocolVersion || r.Header.Get("Mcp-Method") == "" {
			t.Errorf("missing standard headers: %v", r.Header)
		}
		if r.Header.Get("Authorization") != "Bearer user" {
			t.Error("authentication header lost")
		}
		handler.ServeHTTP(w, r)
	}))
	defer peer.Close()
	client, err := Connect(t.Context(), peer.URL, Options{Headers: map[string]string{"Authorization": "Bearer user"}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if client.NegotiatedVersion() != statelessProtocolVersion || client.ServerInfo().Name != "current-peer" || !client.SupportsTools() {
		t.Fatalf("discovery not used: version=%s info=%+v caps=%+v", client.NegotiatedVersion(), client.ServerInfo(), client.Capabilities())
	}
	if !slices.Contains(client.SupportedVersions(), statelessProtocolVersion) {
		t.Fatalf("discovery versions = %v", client.SupportedVersions())
	}
	params := map[string]any{"value": json.Number("9007199254740993"), "_meta": map[string]any{"vendor/trace": "kept", mcp.MetaKeyProtocolVersion: "obsolete"}}
	before, _ := json.Marshal(params)
	for range 2 {
		raw, err := client.RawRequest(t.Context(), "vendor/future", params)
		if err != nil {
			t.Fatal(err)
		}
		var result futureResult
		if err := json.Unmarshal(raw, &result); err != nil || result.Value != "9007199254740993" || !reflect.DeepEqual(result.Vendor, map[string]any{"kept": true}) {
			t.Fatalf("raw extension lost fields: %s, %v", raw, err)
		}
	}
	after, _ := json.Marshal(params)
	if string(before) != string(after) {
		t.Fatal("framing mutated caller metadata")
	}
	if initialized.Load() != 0 || calls.Load() != 2 {
		t.Fatalf("stateless lifecycle: initialize=%d calls=%d", initialized.Load(), calls.Load())
	}
}

func TestDiscoveryHTTPFailureFallsBackToLegacyTasks(t *testing.T) {
	for _, status := range []int{400, 404, 405, 501} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				req := decodeRPCRequest(t, r)
				switch req.Method {
				case "server/discover":
					http.Error(w, "legacy endpoint", status)
				case "initialize":
					writeJSONRPC(w, req.ID, map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{"tasks": map[string]any{"list": map[string]any{}}}, "serverInfo": map[string]any{"name": "legacy", "version": "1"}})
				case "notifications/initialized":
					w.WriteHeader(http.StatusAccepted)
				default:
					writeJSONRPC(w, req.ID, map[string]any{})
				}
			}))
			defer peer.Close()
			client, err := Connect(t.Context(), peer.URL, Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if client.NegotiatedVersion() != "2025-11-25" || client.ProtocolEra() != EraLegacy || client.Capabilities()["tasks"] == nil {
				t.Fatalf("legacy Tasks capabilities lost: %+v", client.Capabilities())
			}
			if err := client.Ping(t.Context()); err != nil {
				t.Fatal(err)
			}
		})
	}
}
