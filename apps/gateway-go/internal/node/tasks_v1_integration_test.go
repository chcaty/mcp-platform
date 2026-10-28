package node

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/mcp-platform/mcptasks"
)

func legacyTaskSnapshot(id, status string) map[string]any {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	return map[string]any{"taskId": id, "status": status, "createdAt": "2026-10-28T00:00:00Z", "lastUpdatedAt": now, "ttl": nil}
}

func legacyTaskPeer(t *testing.T) *fakeDownstream {
	t.Helper()
	peer := newFakeDownstream(t)
	peer.setHandshake(mcptasks.ProtocolVersionV1, map[string]any{"tools": map[string]any{}, "tasks": map[string]any{
		"list": map[string]any{}, "cancel": map[string]any{}, "requests": map[string]any{"tools": map[string]any{"call": map[string]any{}}},
	}})
	peer.tools[0]["execution"] = map[string]any{"taskSupport": "optional"}
	peer.setToolsCallResult(map[string]any{"task": legacyTaskSnapshot("down-1", "working"), "_meta": map[string]any{"vendor/trace": "preserved"}})
	peer.setTaskResult(func(method string, params map[string]any) map[string]any {
		switch method {
		case mcptasks.MethodResultV1:
			return map[string]any{"content": []any{map[string]any{"type": "text", "text": "done"}}, "vendor/result": true}
		case mcptasks.MethodListV1:
			if params["cursor"] == "next" {
				return map[string]any{"tasks": []any{legacyTaskSnapshot("down-2", "completed")}}
			}
			return map[string]any{"tasks": []any{legacyTaskSnapshot("down-1", "working")}, "nextCursor": "next"}
		case mcptasks.MethodCancel:
			return legacyTaskSnapshot(params["taskId"].(string), "cancelled")
		default:
			return legacyTaskSnapshot(params["taskId"].(string), "completed")
		}
	})
	return peer
}

func legacyHTTPTask(t *testing.T, n *Node, method string, params map[string]any) map[string]any {
	t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	w := doServe(t, n, http.MethodPost, "/mcp/srv-1", string(body), http.Header{"Mcp-Protocol-Version": {mcptasks.ProtocolVersionV1}})
	if w.Code != http.StatusOK {
		t.Fatalf("%s HTTP %d: %s", method, w.Code, w.Body.String())
	}
	return rpcResult(t, decodeJSON(t, w))
}

func TestTasksV1HTTPCreateGetResultCancelAndList(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	peer := legacyTaskPeer(t)
	registerServer(t, n, "srv-1", peer, true)
	initialized := legacyHTTPTask(t, n, "initialize", map[string]any{
		"protocolVersion": mcptasks.ProtocolVersionV1, "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "legacy", "version": "1"},
	})
	caps, err := mcptasks.ReadServerTaskCapabilitiesV1(initialized["capabilities"].(map[string]any))
	if err != nil || !mcptasks.HasTaskToolCallCapabilityV1(caps) || !mcptasks.HasTaskListCapabilityV1(caps) {
		t.Fatalf("V1 negotiation missing capabilities: %+v, %v", initialized, err)
	}
	created := legacyHTTPTask(t, n, "tools/call", map[string]any{"name": "echo", "task": map[string]any{}})
	token := created["task"].(map[string]any)["taskId"].(string)
	if token == "down-1" || created["_meta"].(map[string]any)["vendor/trace"] != "preserved" {
		t.Fatalf("creation lost routing or metadata: %+v", created)
	}
	get := legacyHTTPTask(t, n, mcptasks.MethodGet, map[string]any{"taskId": token})
	if get["taskId"] != token || get["status"] != "completed" {
		t.Fatalf("get = %+v", get)
	}
	result := legacyHTTPTask(t, n, mcptasks.MethodResultV1, map[string]any{"taskId": token})
	if result["vendor/result"] != true || result["taskId"] != nil {
		t.Fatalf("result must contain the original operation output: %+v", result)
	}
	if cancelled := legacyHTTPTask(t, n, mcptasks.MethodCancel, map[string]any{"taskId": token}); cancelled["status"] != "cancelled" {
		t.Fatalf("V1 cancel did not return a task snapshot: %+v", cancelled)
	}
	// Shared downstream sessions are not a platform ownership authority. Only
	// tasks this identity already created can be returned by its list page.
	peer.setToolsCallResult(map[string]any{"task": legacyTaskSnapshot("down-2", "working")})
	legacyHTTPTask(t, n, "tools/call", map[string]any{"name": "echo", "task": map[string]any{}})
	page := legacyHTTPTask(t, n, mcptasks.MethodListV1, map[string]any{})
	cursor, _ := page["nextCursor"].(string)
	if cursor == "" || cursor == "next" {
		t.Fatalf("unbound downstream cursor: %+v", page)
	}
	page = legacyHTTPTask(t, n, mcptasks.MethodListV1, map[string]any{"cursor": cursor})
	if page["nextCursor"] != nil || len(page["tasks"].([]any)) != 1 {
		t.Fatalf("last page = %+v", page)
	}
	listedToken := page["tasks"].([]any)[0].(map[string]any)["taskId"].(string)
	if listedToken == "down-2" {
		t.Fatal("listing leaked the downstream task ID")
	}
	for _, method := range []string{mcptasks.MethodGet, mcptasks.MethodResultV1, mcptasks.MethodCancel} {
		requests := peer.seenMethod(method)
		if len(requests) != 1 || requests[0].Params["taskId"] != "down-1" {
			t.Fatalf("%s not routed correctly: %+v", method, requests)
		}
	}
	requests := peer.seenMethod(mcptasks.MethodListV1)
	if len(requests) != 2 || requests[1].Params["cursor"] != "next" {
		t.Fatalf("cursor not resumed at its downstream: %+v", requests)
	}
}

func TestV1TaskCannotUseV2Methods(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	peer := legacyTaskPeer(t)
	registerServer(t, n, "srv-1", peer, true)
	route := defaultRoute()
	route.Generation = "v1"
	token := mintTaskToken(t, n, route, testUser())
	error := rpcError(t, runTask(t, n, mcptasks.MethodUpdate, fmt.Sprintf(`{"taskId":%q,"inputResponses":{}}`, token), testUser(), "update"))
	if error["code"] != float64(-32602) || len(peer.seenMethod(mcptasks.MethodUpdate)) != 0 {
		t.Fatalf("V1 update should be rejected without forwarding: %+v", error)
	}
}

func TestTasksV1ListResumesAfterAnUnownedPage(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	peer := legacyTaskPeer(t)
	registerServer(t, n, "srv-1", peer, true)
	peer.setToolsCallResult(map[string]any{"task": legacyTaskSnapshot("down-2", "working")})
	created := legacyHTTPTask(t, n, "tools/call", map[string]any{"name": "echo", "task": map[string]any{}})
	token := created["task"].(map[string]any)["taskId"].(string)
	page := legacyHTTPTask(t, n, mcptasks.MethodListV1, map[string]any{})
	cursor, _ := page["nextCursor"].(string)
	if len(page["tasks"].([]any)) != 0 || cursor == "" || cursor == "next" {
		t.Fatalf("filtered page lost its scoped continuation: %+v", page)
	}
	page = legacyHTTPTask(t, n, mcptasks.MethodListV1, map[string]any{"cursor": cursor})
	items := page["tasks"].([]any)
	if len(items) != 1 || page["nextCursor"] != nil {
		t.Fatalf("owned task was lost after an unowned page: %+v", page)
	}
	// Existing opaque IDs remain usable after the list page, even though the
	// list token can be freshly encoded with the same original ownership expiry.
	if result := legacyHTTPTask(t, n, mcptasks.MethodGet, map[string]any{"taskId": token}); result["taskId"] != token {
		t.Fatalf("existing task token stopped routing: %+v", result)
	}
}
