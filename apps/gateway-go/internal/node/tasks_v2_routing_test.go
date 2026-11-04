package node

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/mcptasks"
)

func TestTasksV2DispatchErrorsPrecedeTaskRouting(t *testing.T) {
	for _, method := range []string{mcptasks.MethodGet, mcptasks.MethodUpdate, mcptasks.MethodCancel, mcptasks.MethodResultV1, mcptasks.MethodListV1} {
		t.Run(method, func(t *testing.T) {
			n := newTestNode(t, func(c *config.Config) { c.AuthMode = "none" })
			peer := newFakeDownstream(t)
			peer.setHandshake(mcptasks.SpecVersion, tasksInitializeCapabilities())
			registerServer(t, n, "srv-1", peer, true)
			params := map[string]any{"taskId": "unknown-task", "inputResponses": map[string]any{}, "_meta": map[string]any{
				"io.modelcontextprotocol/protocolVersion": mcptasks.SpecVersion, "io.modelcontextprotocol/clientCapabilities": map[string]any{},
			}}
			want := float64(mcptasks.MissingCapabilityCode)
			if method == mcptasks.MethodResultV1 || method == mcptasks.MethodListV1 {
				params = mcptasks.WithCapability(params)
				want = -32601
			}
			response := taskRoutingRequest(t, n, method, params, "unknown-task")
			problem := rpcError(t, decodeJSON(t, response))
			if problem["code"] != want {
				t.Fatalf("error=%v, want code %v before task ID decoding", problem, want)
			}
			if want == mcptasks.MissingCapabilityCode && problem["data"] == nil {
				t.Fatal("missing requiredCapabilities error data")
			}
			if len(peer.seenMethod(method)) != 0 {
				t.Fatal("rejected task request reached downstream")
			}
		})
	}
}

func TestTasksV2NameHeaderMatchesTaskID(t *testing.T) {
	for _, method := range []string{mcptasks.MethodGet, mcptasks.MethodUpdate, mcptasks.MethodCancel} {
		for _, name := range []string{"matching", "missing", "mismatched"} {
			t.Run(method+"/"+name, func(t *testing.T) {
				n := newTestNode(t, func(c *config.Config) { c.AuthMode = "none" })
				peer := newFakeDownstream(t)
				peer.setHandshake(mcptasks.SpecVersion, tasksInitializeCapabilities())
				peer.setToolsCallResult(createTaskResult("down-1"))
				peer.setTaskResult(func(method string, _ map[string]any) map[string]any {
					if method != mcptasks.MethodGet {
						return map[string]any{"resultType": "complete"}
					}
					result := createTaskResult("down-1")
					result["resultType"] = "complete"
					return result
				})
				registerServer(t, n, "srv-1", peer, true)
				created := rpcResult(t, decodeJSON(t, currentTaskHTTP(t, n, "tools/call", map[string]any{"name": "echo"})))
				taskID := created["taskId"].(string)
				header := taskID
				if name == "missing" {
					header = ""
				} else if name == "mismatched" {
					header = "another-task"
				}
				params := mcptasks.WithCapability(map[string]any{"taskId": taskID, "inputResponses": map[string]any{}})
				response := taskRoutingRequest(t, n, method, params, header)
				if name == "matching" {
					if response.Code != http.StatusOK {
						t.Fatalf("matching header HTTP %d: %s", response.Code, response.Body.String())
					}
					rpcResult(t, decodeJSON(t, response))
				} else {
					if response.Code != http.StatusBadRequest || rpcError(t, decodeJSON(t, response))["code"] != float64(-32020) {
						t.Fatalf("invalid task header HTTP %d: %s", response.Code, response.Body.String())
					}
					if len(peer.seenMethod(method)) != 0 {
						t.Fatal("mismatched task header reached downstream")
					}
				}
			})
		}
	}
}

func TestTasksV2IgnoresLegacyToolTaskHint(t *testing.T) {
	n := newTestNode(t, func(c *config.Config) { c.AuthMode = "none" })
	peer := newFakeDownstream(t)
	peer.setHandshake(mcptasks.SpecVersion, tasksInitializeCapabilities())
	registerServer(t, n, "srv-1", peer, true)
	response := currentTaskHTTP(t, n, "tools/call", map[string]any{"name": "echo", "task": map[string]any{"ttl": 60000}})
	result := rpcResult(t, decodeJSON(t, response))
	if result["resultType"] != "complete" || result["taskId"] != nil {
		t.Fatalf("legacy hint promoted a synchronous tool: %v", result)
	}
	requests := peer.seenMethod("tools/call")
	if len(requests) != 1 || requests[0].Params["task"] != nil {
		t.Fatalf("legacy task hint was not ignored on the modern path: %v", requests)
	}
}

func taskRoutingRequest(t *testing.T, n *Node, method string, params map[string]any, name string) *httptest.ResponseRecorder {
	t.Helper()
	meta, _ := params["_meta"].(map[string]any)
	meta["io.modelcontextprotocol/protocolVersion"] = mcptasks.SpecVersion
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	headers := http.Header{"Mcp-Protocol-Version": {mcptasks.SpecVersion}, "Mcp-Method": {method}, "Content-Type": {"application/json"}, "Accept": {"application/json, text/event-stream"}}
	if name != "" {
		headers.Set("Mcp-Name", name)
	}
	return doServe(t, n, http.MethodPost, "/mcp/srv-1", string(body), headers)
}
