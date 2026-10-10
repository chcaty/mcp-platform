package node

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/mcp-platform/mcptasks"
)

func currentTaskHTTP(t *testing.T, n *Node, method string, params map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	params = mcptasks.WithCapability(params)
	params["_meta"].(map[string]any)["io.modelcontextprotocol/protocolVersion"] = mcptasks.SpecVersion
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	headers := http.Header{"Mcp-Protocol-Version": {mcptasks.SpecVersion}, "Mcp-Method": {method}, "Content-Type": {"application/json"}, "Accept": {"application/json, text/event-stream"}}
	if name, ok := params["name"].(string); ok {
		headers.Set("Mcp-Name", name)
	}
	if taskID, ok := params["taskId"].(string); ok {
		headers.Set("Mcp-Name", taskID)
	}
	return doServe(t, n, http.MethodPost, "/mcp/srv-1", string(body), headers)
}

func TestTasksV2InputRoundtripAndCancel(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	peer := newFakeDownstream(t)
	peer.setHandshake(mcptasks.SpecVersion, tasksInitializeCapabilities())
	peer.setToolsCallResult(createTaskResult("down-1"))
	registerServer(t, n, "srv-1", peer, true)
	created := rpcResult(t, decodeJSON(t, currentTaskHTTP(t, n, "tools/call", map[string]any{"name": "echo"})))
	token := created["taskId"].(string)
	var updated atomic.Bool
	peer.setTaskResult(func(method string, params map[string]any) map[string]any {
		if !mcptasks.HasClientCapability(params) {
			t.Errorf("request %s lost per-request capability", method)
		}
		if method == mcptasks.MethodUpdate {
			responses := params["inputResponses"].(map[string]any)
			if responses["question"] == nil {
				t.Error("input response was lost")
			}
			updated.Store(true)
			return map[string]any{"resultType": "complete"}
		}
		if method == mcptasks.MethodCancel {
			return map[string]any{"resultType": "complete"}
		}
		snapshot := createTaskResult("down-1")
		snapshot["resultType"] = "complete"
		if !updated.Load() {
			snapshot["status"] = "input_required"
			snapshot["inputRequests"] = map[string]any{"question": map[string]any{
				"method": "elicitation/create", "params": map[string]any{"message": "Continue?", "requestedSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
			}}
		}
		return snapshot
	})
	get := rpcResult(t, decodeJSON(t, currentTaskHTTP(t, n, mcptasks.MethodGet, map[string]any{"taskId": token})))
	if get["status"] != "input_required" || get["inputRequests"] == nil {
		t.Fatalf("get lost task input: %+v", get)
	}
	update := rpcResult(t, decodeJSON(t, currentTaskHTTP(t, n, mcptasks.MethodUpdate, map[string]any{"taskId": token, "inputResponses": map[string]any{
		"question": map[string]any{"action": "accept", "content": map[string]any{}},
	}})))
	if update["resultType"] != "complete" {
		t.Fatalf("update = %+v", update)
	}
	rpcResult(t, decodeJSON(t, currentTaskHTTP(t, n, mcptasks.MethodCancel, map[string]any{"taskId": token})))
	get = rpcResult(t, decodeJSON(t, currentTaskHTTP(t, n, mcptasks.MethodGet, map[string]any{"taskId": token})))
	if get["status"] == nil || len(peer.seenMethod(mcptasks.MethodGet)) != 2 {
		t.Fatalf("cancel ACK incorrectly answered a subsequent get: %+v", get)
	}
}
