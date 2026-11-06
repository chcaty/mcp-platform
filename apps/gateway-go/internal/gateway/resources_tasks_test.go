package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/gateway/internal/routetarget"
	"github.com/mcp-platform/gateway/internal/tasktoken"
	"github.com/mcp-platform/mcptasks"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

func TestTaskCompletionLearnsTheOriginalResourceRuntime(t *testing.T) {
	for _, generation := range []string{"v1", "v2"} {
		t.Run(generation, func(t *testing.T) {
			first, producer := newFakeDownstream(t), newFakeDownstream(t)
			h, reg := newHarness(t, first, allAccess)
			config := registry.RouteConfig{Enabled: true, Expose: true, Pods: []contracts.RoutePodEntry{
				{PodID: "a", URL: first.srv.URL, Status: "ready"}, {PodID: "b", URL: producer.srv.URL, Status: "ready"},
			}}
			if err := reg.Reload(t.Context(), "srv-1", config); err != nil {
				t.Fatal(err)
			}
			codec := tasktoken.New([]string{"resource-task-key"})
			h.tasks.Tokens = codec
			target := routetarget.ID(config.ToRouteServerEntry(), "b", config.CapabilityRevision)
			token, err := codec.Encode(tasktoken.Route{SourceServerID: "srv-1", AuthorizationID: "srv-1", AuditServerID: "srv-1", DownstreamTaskID: "task", PodID: "b", TargetID: target, Generation: generation}, testUser())
			if err != nil {
				t.Fatal(err)
			}
			const uri = "generated://async-result"
			toolResult := map[string]any{"content": []any{map[string]any{"type": "resource_link", "uri": uri}}}
			method, version := mcptasks.MethodGet, mcptasks.SpecVersion
			result := map[string]any{"resultType": "complete", "taskId": token, "status": "completed", "result": toolResult}
			if generation == "v1" {
				method, version, result = mcptasks.MethodResultV1, mcptasks.ProtocolVersionV1, toolResult
			}
			h.taskHandler = func(_ context.Context, body []byte, _ *contracts.UserContext, _ string) []byte {
				var request struct {
					Method string
					ID     any
				}
				_ = json.Unmarshal(body, &request)
				if request.Method != method {
					return nil
				}
				response, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
				return response
			}
			poll := func() {
				params := map[string]any{"taskId": token, "serverId": "spoofed-server"}
				if generation == "v2" {
					params = mcptasks.WithCapability(params)
					params["_meta"].(map[string]any)["io.modelcontextprotocol/protocolVersion"] = version
				}
				body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
				r := httptest.NewRequest(http.MethodPost, "/mcp/srv-1", strings.NewReader(string(body)))
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("Accept", "application/json, text/event-stream")
				r.Header.Set("Mcp-Protocol-Version", version)
				r.Header.Set("Mcp-Method", method)
				r.Header.Set("Mcp-Name", token)
				w := httptest.NewRecorder()
				h.ServeMCP(w, r, testUser(), "async-resource", "srv-1")
				var response map[string]any
				if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response["error"] != nil {
					t.Fatalf("poll=%s err=%v", w.Body.String(), err)
				}
			}
			poll()
			_, response := doServe(t, h, "resources/read", `{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"`+uri+`"}}`, testUser(), "read", "srv-1")
			if response["error"] != nil || len(producer.seen("resources/read")) != 1 || len(first.seen("resources/read")) != 0 {
				t.Fatalf("async resource routed incorrectly: %v", response)
			}
			// A cached terminal result still names the old producer after removal.
			config.Pods = config.Pods[:1]
			if err := reg.Reload(t.Context(), "srv-1", config); err != nil {
				t.Fatal(err)
			}
			poll()
			_, response = doServe(t, h, "resources/read", `{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"`+uri+`"}}`, testUser(), "stale", "srv-1")
			if response["error"] == nil || len(first.seen("resources/read")) != 0 {
				t.Fatalf("cached result switched runtime: %v", response)
			}
		})
	}
}

func TestTaskResourceLearningRejectsUnsuccessfulOrUnboundResults(t *testing.T) {
	peer := newFakeDownstream(t)
	h, _ := newHarness(t, peer, allAccess)
	codec := tasktoken.New([]string{"resource-task-key"})
	h.tasks.Tokens = codec
	route := tasktoken.Route{SourceServerID: "srv-1", AuthorizationID: "srv-1", AuditServerID: "srv-1", DownstreamTaskID: "task", Generation: "v2", PodID: "b", TargetID: strings.Repeat("a", 43)}
	token, err := codec.Encode(route, testUser())
	if err != nil {
		t.Fatal(err)
	}
	unbound := route
	unbound.PodID, unbound.TargetID = "", ""
	unboundToken, err := codec.Encode(unbound, testUser())
	if err != nil {
		t.Fatal(err)
	}
	other := *testUser()
	other.Subject = "other"
	foreignToken, err := codec.Encode(route, &other)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, status, token, endpoint           string
		rpcError, isError, revoked, publication bool
	}{
		{name: "working", status: "working", token: token, endpoint: "srv-1"},
		{name: "RPC error", status: "completed", token: token, endpoint: "srv-1", rpcError: true},
		{name: "tool error", status: "completed", token: token, endpoint: "srv-1", isError: true},
		{name: "raw task ID", status: "completed", token: "task", endpoint: "srv-1"},
		{name: "foreign endpoint", status: "completed", token: token, endpoint: "other"},
		{name: "legacy unbound token", status: "completed", token: unboundToken, endpoint: "srv-1"},
		{name: "another owner", status: "completed", token: foreignToken, endpoint: "srv-1"},
		{name: "call revoked", status: "completed", token: token, endpoint: "srv-1", revoked: true},
		{name: "another publication", status: "completed", token: token, publication: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			h.grants, h.publication = allAccess, nil
			if test.revoked {
				h.grants = discoverOnly
			}
			if test.publication {
				h.publication = &publicationRoute{id: "selected"}
			}
			uri := "generated://" + test.name
			params, _ := json.Marshal(map[string]any{"taskId": test.token, "serverId": "srv-1"})
			response := map[string]any{"result": map[string]any{"status": test.status, "result": map[string]any{"isError": test.isError, "content": []any{map[string]any{"type": "resource_link", "uri": uri}}}}}
			if test.rpcError {
				response["error"] = map[string]any{"code": -32603, "message": "failed"}
			}
			body, _ := json.Marshal(response)
			h.rememberTaskLinkedResources(t.Context(), testUser(), test.endpoint, &jsonrpc.Request{Method: mcptasks.MethodGet, Params: params}, body)
			owners, err := h.learned.Targets(t.Context(), contracts.LearnedResourceKey(testUser(), uri, h.resourceScope()))
			if err != nil || len(owners) != 0 {
				t.Fatalf("unsuccessful/unbound response learned: %v %v", owners, err)
			}
		})
	}
}
