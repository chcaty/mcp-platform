package node

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/gateway/internal/tasktoken"
)

// --- helpers ---

func mintTaskToken(t *testing.T, n *Node, route tasktoken.Route, user *contracts.UserContext) string {
	t.Helper()
	if route.TargetID == "" {
		if snapshot := n.reg.Get(route.SourceServerID); snapshot != nil {
			route.TargetID = tasktoken.TargetID(snapshot.Config.ToRouteServerEntry(), route.PodID, snapshot.Config.CapabilityRevision)
		}
	}
	tok, err := n.taskTokenCodec().Encode(route, user)
	if err != nil {
		t.Fatalf("Encode task token: %v", err)
	}
	return tok
}

func seedTaskRecord(t *testing.T, n *Node, taskID, serverID, podID, status string, user *contracts.UserContext, result any) {
	t.Helper()
	rec := &contracts.TaskRecord{
		TaskID:         taskID,
		SourceServerID: serverID,
		PodID:          podID,
		OwnerHash:      tasktoken.OwnerHash(user),
		Status:         status,
		CreatedAt:      time.Now().UTC().Format(time.RFC3339Nano),
		UpdatedAt:      time.Now().UTC().Format(time.RFC3339Nano),
		ExpiresAt:      time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano),
		Result:         result,
	}
	if err := n.taskStore().Set(context.Background(), rec); err != nil {
		t.Fatalf("seed task record: %v", err)
	}
}

// runTask drives handleTaskRequest and decodes the JSON-RPC response.
func runTask(t *testing.T, n *Node, method, paramsJSON string, user *contracts.UserContext, requestID string) map[string]any {
	t.Helper()
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, method, paramsJSON)
	raw := n.handleTaskRequest(context.Background(), []byte(body), user, requestID)
	if raw == nil {
		t.Fatalf("%s was not handled as a task method", method)
	}
	var resp map[string]any
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("response not JSON-RPC: %v\n%s", err, raw)
	}
	if resp["jsonrpc"] != "2.0" {
		t.Fatalf("envelope = %s", raw)
	}
	return resp
}

func rpcError(t *testing.T, resp map[string]any) map[string]any {
	t.Helper()
	errObj, ok := resp["error"].(map[string]any)
	if !ok {
		t.Fatalf("expected an error response, got %v", resp)
	}
	return errObj
}

func rpcResult(t *testing.T, resp map[string]any) map[string]any {
	t.Helper()
	res, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("expected a result response, got %v", resp)
	}
	return res
}

func defaultRoute() tasktoken.Route {
	return tasktoken.Route{
		SourceServerID:   "srv-1",
		DownstreamTaskID: "down-1",
		AuthorizationID:  "srv-1",
		AuditServerID:    "srv-1",
	}
}

// --- task routing / lifecycle ---------------------------------------------

func TestTasksGetForwardedToDownstream(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	registerServerWithGrants(t, n, "srv-1", downstream, allAccess())
	user := testUser()

	token := mintTaskToken(t, n, defaultRoute(), user)
	resp := runTask(t, n, "tasks/get", fmt.Sprintf(`{"taskId":%q}`, token), user, "req-1")

	result := rpcResult(t, resp)
	// The external task id (the signed token) is handed back to the caller...
	if result["taskId"] != token {
		t.Fatalf("result taskId = %v, want the external token", result["taskId"])
	}
	if result["status"] != "working" {
		t.Fatalf("result = %#v", result)
	}

	// ...while the downstream receives the opaque downstream task id.
	var call *downstreamRequest
	for _, req := range downstream.seen() {
		if req.Method == "tasks/get" {
			r := req
			call = &r
		}
	}
	if call == nil {
		t.Fatal("tasks/get not forwarded downstream")
	}
	if call.Params["taskId"] != "down-1" {
		t.Fatalf("downstream taskId = %v, want down-1", call.Params["taskId"])
	}
	meta, _ := call.Params["_meta"].(map[string]any)
	if meta == nil {
		t.Fatalf("_meta not injected: %#v", call.Params)
	}
	if meta["com.mcp-platform/request-id"] != "req-1" {
		t.Fatalf("request-id = %v", meta["com.mcp-platform/request-id"])
	}
	if userCtx, _ := meta["com.mcp-platform/user-context"].(map[string]any); userCtx["subject"] != "alice" {
		t.Fatalf("user-context = %#v", meta["com.mcp-platform/user-context"])
	}
}

func TestTasksGetAnsweredFromStore(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	registerServerWithGrants(t, n, "srv-1", downstream, allAccess())
	user := testUser()

	seedTaskRecord(t, n, "down-1", "srv-1", "", contracts.TaskStatusCompleted, user,
		map[string]any{"taskId": "down-1", "status": "completed", "value": 42})

	token := mintTaskToken(t, n, defaultRoute(), user)
	resp := runTask(t, n, "tasks/get", fmt.Sprintf(`{"taskId":%q}`, token), user, "req-1")

	result := rpcResult(t, resp)
	if result["taskId"] != token {
		t.Fatalf("store answer must carry the external task id, got %v", result["taskId"])
	}
	if result["value"].(float64) != 42 {
		t.Fatalf("result = %#v", result)
	}
	// The downstream must not be bothered for an already-terminal task.
	for _, req := range downstream.seen() {
		if strings.HasPrefix(req.Method, "tasks/") {
			t.Fatalf("terminal task must be answered from the store, saw %s", req.Method)
		}
	}
}

func TestTasksUpdateTerminalResultIsStored(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	// A task is pinned to the replica that created it, so the server has to
	// publish replicas for the pin to resolve. The record used to name a pod the
	// route never published, and only passed because a pinned lookup silently
	// fell back to the default connection — rerouting a task to a replica that
	// never held its state.
	replica := newFakeDownstream(t)
	if err := n.reg.Reload(context.Background(), "srv-1", registry.RouteConfig{
		DisplayName: "srv-1", URL: downstream.srv.URL, Transport: "http", Expose: true, Enabled: true,
		Pods: []contracts.RoutePodEntry{
			{PodID: "p0", URL: downstream.srv.URL, Status: "ready"},
			{PodID: "p1", URL: replica.srv.URL, Status: "ready"},
		},
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	setDocument(n, allAccess())
	user := testUser()
	seedTaskRecord(t, n, "down-1", "srv-1", "p1", contracts.TaskStatusWorking, user, nil)

	replica.setTaskResult(func(method string, params map[string]any) map[string]any {
		return map[string]any{"taskId": "down-1", "status": "completed", "value": 7}
	})

	route := defaultRoute()
	route.PodID = "p1"
	token := mintTaskToken(t, n, route, user)
	resp := runTask(t, n, "tasks/update", fmt.Sprintf(`{"taskId":%q,"inputResponses":{}}`, token), user, "req-1")
	result := rpcResult(t, resp)
	if result["status"] != "completed" {
		t.Fatalf("result = %#v", result)
	}
	// The pinned replica must be the one that was asked.
	if len(replica.seenMethod("tasks/update")) != 1 {
		t.Fatalf("the task's own replica was not addressed: %v", replica.seen())
	}
	if len(downstream.seenMethod("tasks/update")) != 0 {
		t.Fatalf("a task must not be rerouted to another replica: %v", downstream.seen())
	}

	rec, err := n.taskStore().Get(context.Background(), "down-1", "srv-1")
	if err != nil || rec == nil {
		t.Fatalf("record missing after terminal update: %v, %v", rec, err)
	}
	if rec.Status != contracts.TaskStatusCompleted {
		t.Fatalf("store status = %q, want completed", rec.Status)
	}
	stored, _ := rec.Result.(map[string]any)
	if stored == nil || stored["value"].(float64) != 7 {
		t.Fatalf("store result = %#v", rec.Result)
	}
	// The stored result also carries the external id for store-side answers.
	if stored["taskId"] != token {
		t.Fatalf("stored taskId = %v, want %v", stored["taskId"], token)
	}

	// A later get is answered from the store without a downstream round-trip.
	before := len(downstream.seen())
	resp = runTask(t, n, "tasks/get", fmt.Sprintf(`{"taskId":%q}`, token), user, "req-2")
	if rpcResult(t, resp)["taskId"] != token {
		t.Fatalf("store answer = %#v", resp)
	}
	if len(downstream.seen()) != before {
		t.Fatal("terminal get must not hit the downstream")
	}
}

func TestTasksCancelForwarded(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	registerServerWithGrants(t, n, "srv-1", downstream, allAccess())
	user := testUser()
	seedTaskRecord(t, n, "down-1", "srv-1", "", contracts.TaskStatusWorking, user, nil)

	downstream.setTaskResult(func(method string, params map[string]any) map[string]any {
		if method != "tasks/cancel" {
			t.Errorf("method = %s, want tasks/cancel", method)
		}
		return map[string]any{"taskId": params["taskId"], "status": "canceled"}
	})

	token := mintTaskToken(t, n, defaultRoute(), user)
	resp := runTask(t, n, "tasks/cancel", fmt.Sprintf(`{"taskId":%q}`, token), user, "req-1")
	if result := rpcResult(t, resp); result["status"] != "cancelled" {
		t.Fatalf("result = %#v", result)
	}
}

func TestTasksOwnerBinding(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	registerServerWithGrants(t, n, "srv-1", downstream, allAccess())
	owner := testUser()
	stranger := &contracts.UserContext{Subject: "mallory", Username: "mallory", Issuer: "https://issuer"}

	seedTaskRecord(t, n, "down-1", "srv-1", "", contracts.TaskStatusWorking, owner, nil)

	// The token is signed for `owner`, so `stranger` cannot decode it at all.
	ownerToken := mintTaskToken(t, n, defaultRoute(), owner)
	resp := runTask(t, n, "tasks/get", fmt.Sprintf(`{"taskId":%q}`, ownerToken), stranger, "req-1")
	if errObj := rpcError(t, resp); int(errObj["code"].(float64)) != -32602 {
		t.Fatalf("stranger with foreign token: %#v", errObj)
	}

	// Even a stranger-minted valid token hits the store OwnerHash binding.
	strangerToken := mintTaskToken(t, n, defaultRoute(), stranger)
	resp = runTask(t, n, "tasks/get", fmt.Sprintf(`{"taskId":%q}`, strangerToken), stranger, "req-2")
	errObj := rpcError(t, resp)
	if int(errObj["code"].(float64)) != -32602 || errObj["message"] != "Task not found" {
		t.Fatalf("owner binding error = %#v", errObj)
	}
}

func TestTasksReplicaGoneFailsTask(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	// Pod-based server: only pod "p1" exists; the task was pinned to "ghost".
	if err := n.reg.Reload(context.Background(), "srv-1", registryRoutePods(downstream.srv.URL, "p1")); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	setDocument(n, allAccess())
	user := testUser()
	seedTaskRecord(t, n, "down-1", "srv-1", "ghost", contracts.TaskStatusWorking, user, nil)

	token := mintTaskToken(t, n, defaultRoute(), user)
	resp := runTask(t, n, "tasks/get", fmt.Sprintf(`{"taskId":%q}`, token), user, "req-1")
	errObj := rpcError(t, resp)
	if int(errObj["code"].(float64)) != -32000 {
		t.Fatalf("replica-gone error = %#v", errObj)
	}
	if !strings.Contains(errObj["message"].(string), "no longer available") {
		t.Fatalf("error message = %v", errObj["message"])
	}

	rec, _ := n.taskStore().Get(context.Background(), "down-1", "srv-1")
	if rec == nil || rec.Status != contracts.TaskStatusFailed {
		t.Fatalf("task must be failed in the store, got %+v", rec)
	}
	if !strings.Contains(rec.Error, "no longer available") {
		t.Fatalf("store error = %q", rec.Error)
	}
}

func TestTasksDownstreamRPCError(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	registerServerWithGrants(t, n, "srv-1", downstream, allAccess())
	user := testUser()
	downstream.setTaskResult(func(string, map[string]any) map[string]any { return nil })

	token := mintTaskToken(t, n, defaultRoute(), user)
	resp := runTask(t, n, "tasks/get", fmt.Sprintf(`{"taskId":%q}`, token), user, "req-1")
	errObj := rpcError(t, resp)
	// The downstream's JSON-RPC error code is propagated.
	if int(errObj["code"].(float64)) != -32000 {
		t.Fatalf("error = %#v, want downstream code -32000", errObj)
	}
}

// --- request-level guards --------------------------------------------------

func TestTasksGuardClauses(t *testing.T) {
	t.Parallel()
	user := testUser()

	t.Run("not a task method", func(t *testing.T) {
		t.Parallel()
		n := newTestNode(t, nil)
		if got := n.handleTaskRequest(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call"}`), user, "r"); got != nil {
			t.Fatalf("non-task method returned %s", got)
		}
	})

	t.Run("malformed body", func(t *testing.T) {
		t.Parallel()
		n := newTestNode(t, nil)
		if got := n.handleTaskRequest(context.Background(), []byte(`{not json`), user, "r"); got != nil {
			t.Fatalf("malformed body returned %s", got)
		}
		if got := n.handleTaskRequest(context.Background(), nil, user, "r"); got != nil {
			t.Fatalf("empty body returned %s", got)
		}
	})

	t.Run("tokens disabled", func(t *testing.T) {
		t.Parallel()
		n := newTestNode(t, func(c *config.Config) { c.TaskSecret = "" })
		resp := runTask(t, n, "tasks/get", `{"taskId":"mpt1.x.y"}`, user, "r")
		errObj := rpcError(t, resp)
		if int(errObj["code"].(float64)) != -32601 ||
			errObj["message"] != "MCP Tasks extension was not declared" {
			t.Fatalf("error = %#v", errObj)
		}
	})

	t.Run("invalid params", func(t *testing.T) {
		t.Parallel()
		n := newTestNode(t, nil)
		resp := runTask(t, n, "tasks/get", `42`, user, "r")
		errObj := rpcError(t, resp)
		if int(errObj["code"].(float64)) != -32602 ||
			errObj["message"] != "Invalid MCP task request" {
			t.Fatalf("error = %#v", errObj)
		}
	})

	t.Run("missing task id", func(t *testing.T) {
		t.Parallel()
		n := newTestNode(t, nil)
		resp := runTask(t, n, "tasks/get", `{}`, user, "r")
		errObj := rpcError(t, resp)
		if int(errObj["code"].(float64)) != -32602 || errObj["message"] != "Invalid task ID" {
			t.Fatalf("error = %#v", errObj)
		}
	})

	t.Run("update requires input responses", func(t *testing.T) {
		t.Parallel()
		n := newTestNode(t, nil)
		resp := runTask(t, n, "tasks/update", `{"taskId":"mpt1.aaa.bbb"}`, user, "r")
		errObj := rpcError(t, resp)
		if int(errObj["code"].(float64)) != -32602 ||
			!strings.Contains(errObj["message"].(string), "inputResponses") {
			t.Fatalf("error = %#v", errObj)
		}
	})

	t.Run("bad token", func(t *testing.T) {
		t.Parallel()
		n := newTestNode(t, nil)
		resp := runTask(t, n, "tasks/get", `{"taskId":"mpt1.aaa.bbb"}`, user, "r")
		errObj := rpcError(t, resp)
		if int(errObj["code"].(float64)) != -32602 || errObj["message"] != "invalid task ID" {
			t.Fatalf("error = %#v", errObj)
		}
	})

	t.Run("not authorized", func(t *testing.T) {
		t.Parallel()
		n := newTestNode(t, nil)
		downstream := newFakeDownstream(t)
		registerServerWithGrants(t, n, "srv-1", downstream,
			[]contracts.AccessGrant{{SubjectType: "authenticated", SubjectID: "*", ServerID: "*", Actions: []string{"discover"}}})
		token := mintTaskToken(t, n, defaultRoute(), user)
		resp := runTask(t, n, "tasks/get", fmt.Sprintf(`{"taskId":%q}`, token), user, "r")
		errObj := rpcError(t, resp)
		if int(errObj["code"].(float64)) != -32602 ||
			!strings.Contains(errObj["message"].(string), "Not authorized") {
			t.Fatalf("error = %#v", errObj)
		}
	})

	t.Run("server not connected", func(t *testing.T) {
		t.Parallel()
		n := newTestNode(t, nil)
		setDocument(n, allAccess())
		route := defaultRoute()
		route.SourceServerID = "srv-x"
		route.AuthorizationID = "srv-x"
		token := mintTaskToken(t, n, route, user)
		resp := runTask(t, n, "tasks/get", fmt.Sprintf(`{"taskId":%q}`, token), user, "r")
		errObj := rpcError(t, resp)
		if int(errObj["code"].(float64)) != -32602 ||
			!strings.Contains(errObj["message"].(string), "is not connected") {
			t.Fatalf("error = %#v", errObj)
		}
	})
}

func TestTaskAuditEvents(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	registerServerWithGrants(t, n, "srv-1", downstream, allAccess())
	user := testUser()
	token := mintTaskToken(t, n, defaultRoute(), user)

	runTask(t, n, "tasks/get", fmt.Sprintf(`{"taskId":%q}`, token), user, "req-audit")

	data, err := os.ReadFile(n.cfg.AuditPath)
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	found := false
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var ev contracts.AuditEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("audit line not JSON: %v (%s)", err, line)
		}
		if ev.Action == "task.get" && ev.Allowed && ev.RequestID == "req-audit" &&
			ev.Target == "task" && ev.DurationMs != nil {
			found = true
		}
	}
	if !found {
		t.Fatalf("no task.get audit event found:\n%s", data)
	}
}

// --- orphan sweep ----------------------------------------------------------

func TestSweepTaskOrphans(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	registerServerWithGrants(t, n, "srv-live", downstream, allAccess())
	user := testUser()
	ts := n.taskStore()

	seedTaskRecord(t, n, "gone-1", "srv-gone", "", contracts.TaskStatusWorking, user, nil)
	seedTaskRecord(t, n, "gone-2", "srv-gone", "", contracts.TaskStatusCompleted, user,
		map[string]any{"done": true})
	seedTaskRecord(t, n, "live-1", "srv-live", "", contracts.TaskStatusWorking, user, nil)

	n.mu.Lock()
	n.taskOrphans["srv-gone"] = time.Now().Add(-2 * n.cfg.TaskOrphanGrace) // overdue
	n.taskOrphans["srv-live"] = time.Now().Add(-2 * n.cfg.TaskOrphanGrace) // republished
	n.taskOrphans["srv-fresh"] = time.Now()                                // within grace
	n.mu.Unlock()

	n.sweepTaskOrphans(context.Background())

	gone, _ := ts.Get(context.Background(), "gone-1", "srv-gone")
	if gone == nil || gone.Status != contracts.TaskStatusFailed {
		t.Fatalf("orphaned working task must be failed, got %+v", gone)
	}
	if !strings.Contains(gone.Error, "no longer deployed") {
		t.Fatalf("orphan error = %q", gone.Error)
	}
	// Terminal records keep their result; only the status sweep is skipped.
	done, _ := ts.Get(context.Background(), "gone-2", "srv-gone")
	if done.Status != contracts.TaskStatusCompleted {
		t.Fatalf("terminal task must not be flipped: %+v", done)
	}
	live, _ := ts.Get(context.Background(), "live-1", "srv-live")
	if live.Status != contracts.TaskStatusWorking {
		t.Fatalf("republished server's task must be untouched: %+v", live)
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	if _, ok := n.taskOrphans["srv-gone"]; ok {
		t.Fatal("swept orphan mark must be cleared")
	}
	if _, ok := n.taskOrphans["srv-live"]; ok {
		t.Fatal("republished server's orphan mark must be cleared")
	}
	if _, ok := n.taskOrphans["srv-fresh"]; !ok {
		t.Fatal("orphan still within grace must keep its mark")
	}
}

// registryRoutePods builds a pod-based RouteConfig so replica-pinned tasks can
// be exercised (a single-URL server always falls back to its one connection).
func registryRoutePods(url string, podIDs ...string) registry.RouteConfig {
	pods := make([]contracts.RoutePodEntry, 0, len(podIDs))
	for _, id := range podIDs {
		pods = append(pods, contracts.RoutePodEntry{PodID: id, URL: url})
	}
	return registry.RouteConfig{
		Transport: "http",
		Expose:    true,
		Enabled:   true,
		Pods:      pods,
	}
}
