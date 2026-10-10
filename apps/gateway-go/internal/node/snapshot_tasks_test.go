package node

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/identity"
	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/gateway/internal/routing"
)

// --- downstream credentials through the snapshot ---------------------------

// TestApplySnapshotCarriesDownstreamAuthentication is the end-to-end half of the
// credential chain: a route published with an `authentication` block must reach
// the downstream request. applySnapshot is what translates the document entry
// into registry.RouteConfig, and a field dropped there makes every other layer's
// correctness irrelevant.
func TestApplySnapshotCarriesDownstreamAuthentication(t *testing.T) {
	t.Setenv("TEST_SNAPSHOT_DOWNSTREAM_TOKEN", "snapshot-secret")

	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)

	document := &contracts.RoutesDocument{
		Version:      1,
		ClaimMapping: identity.DefaultClaimMapping(),
		Grants:       allAccess(),
		Servers: map[string]contracts.RouteServerEntry{
			"srv-1": {
				DisplayName: "srv-1",
				URL:         downstream.srv.URL,
				Transport:   "http",
				Expose:      true,
				Headers:     map[string]string{"X-From-Snapshot": "static"},
				Authentication: &contracts.DownstreamAuthentication{
					Type: "bearer", SecretRef: "env:TEST_SNAPSHOT_DOWNSTREAM_TOKEN",
				},
			},
		},
	}
	if err := n.applySnapshot(document); err != nil {
		t.Fatalf("applySnapshot: %v", err)
	}

	w := doServe(t, n, http.MethodPost, "/mcp/srv-1",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}

	calls := downstream.seen()
	if len(calls) == 0 {
		t.Fatal("the downstream was never called")
	}
	for _, call := range calls {
		if got := call.Headers.Get("Authorization"); got != "Bearer snapshot-secret" {
			t.Errorf("%s: Authorization = %q, want the published bearer", call.Method, got)
		}
		if got := call.Headers.Get("X-From-Snapshot"); got != "static" {
			t.Errorf("%s: X-From-Snapshot = %q", call.Method, got)
		}
	}
}

// --- Tasks V2 across the seam ----------------------------------------------

// tasksInitializeCapabilities are the server capabilities a Tasks V2 peer
// declares.
func tasksInitializeCapabilities() map[string]any {
	return map[string]any{
		"tools":      map[string]any{},
		"extensions": map[string]any{contracts.TasksExtensionID: map[string]any{}},
	}
}

// createTaskResult is a CreateTaskResultV2 as a downstream returns it.
//
// `createdAt` is now, because the platform derives the record's expiry from
// `createdAt + ttlMs`: a downstream that declares a task which is already past
// its own lifetime produces a record that is immediately expired — which is what
// the Node Gateway does too, and not something a fixture should accidentally
// reproduce.
func createTaskResult(taskID string) map[string]any {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	return map[string]any{
		"resultType":    "task",
		"taskId":        taskID,
		"status":        contracts.TaskStatusWorking,
		"createdAt":     now,
		"lastUpdatedAt": now,
		"ttlMs":         float64(60_000),
	}
}

// clientAcceptsTasksParams builds a tools/call whose caller declares the tasks
// capability, which is what makes the downstream return a task.
func clientAcceptsTasksParams(toolName string) string {
	return `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + toolName +
		`","_meta":{"io.modelcontextprotocol/clientCapabilities":{"extensions":{"` +
		contracts.TasksExtensionID + `":{}}}}}}`
}

// TestTasksV2EndToEnd walks the whole task chain in one test, because that is the
// seam the unit tests each bypassed: initialize must declare the extension, a
// tools/call must write a task record and hand the caller a platform id, and that
// id must resolve back to the downstream task through tasks/get.
func TestTasksV2EndToEnd(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(c *config.Config) {
		c.TaskStoreEnabled = true
		c.TaskSecret = "task-secret"
	})
	downstream := newFakeDownstream(t)
	downstream.setHandshake("2026-07-28", tasksInitializeCapabilities())
	downstream.setToolsCallResult(createTaskResult("downstream-1"))
	registerServer(t, n, "srv-1", downstream, true)

	// 1. Current stateless discovery declares the extension because a server that
	//    supports it is visible.
	w := currentTaskHTTP(t, n, "server/discover", map[string]any{})
	if w.Code != http.StatusOK {
		t.Fatalf("initialize status = %d", w.Code)
	}
	capabilities := decodeJSON(t, w)["result"].(map[string]any)["capabilities"].(map[string]any)
	extensions, ok := capabilities["extensions"].(map[string]any)
	if !ok {
		t.Fatalf("initialize must declare the tasks extension: %#v", capabilities)
	}
	if _, declared := extensions[contracts.TasksExtensionID]; !declared {
		t.Fatalf("tasks extension missing: %#v", extensions)
	}

	// 2. tools/call with the client capability gets a task back, under a platform
	//    id — not the downstream's.
	w = currentTaskHTTP(t, n, "tools/call", map[string]any{"name": "echo"})
	if w.Code != http.StatusOK {
		t.Fatalf("tools/call status = %d body=%s", w.Code, w.Body.String())
	}
	result, ok := decodeJSON(t, w)["result"].(map[string]any)
	if !ok {
		t.Fatalf("tools/call result = %s", w.Body.String())
	}
	externalID, _ := result["taskId"].(string)
	if !strings.HasPrefix(externalID, "mpt1.") {
		t.Fatalf("taskId = %q, want a platform task token", externalID)
	}
	if result["resultType"] != "task" || result["status"] != contracts.TaskStatusWorking {
		t.Fatalf("the downstream result must be preserved: %#v", result)
	}

	// The downstream must have received the caller's capability, or a
	// task-capable server would have done the work inline instead.
	var callParams map[string]any
	for _, call := range downstream.seen() {
		if call.Method == "tools/call" {
			callParams = call.Params
		}
	}
	if !contracts.HasTaskClientCapability(callParams) {
		t.Fatalf("the tasks capability was not forwarded: %#v", callParams)
	}

	// 3. The task record exists, bound to the owner and the replica.
	store := n.tasks
	if store == nil {
		t.Fatal("no task store")
	}
	route, err := n.taskTokenCodec().Decode(externalID, &contracts.UserContext{Subject: "dev-user", Issuer: "development"})
	if err != nil {
		t.Fatal(err)
	}
	record, err := store.Get(context.Background(), route.RecordKey(), "srv-1")
	if err != nil {
		t.Fatalf("task record lookup: %v", err)
	}
	if record == nil {
		t.Fatal("the task was never recorded: a follow-up poll could not be routed")
	}
	owner := &contracts.UserContext{Subject: "dev-user", Issuer: "development"}
	if record.OwnerHash != routing.TaskOwnerHash(owner) {
		t.Fatalf("ownerHash = %q, want the caller's", record.OwnerHash)
	}
	if record.ExpiresAt == "" || record.CreatedAt == "" {
		t.Fatalf("record timestamps = %+v", record)
	}

	// 4. The opaque id resolves: tasks/get is routed with the DOWNSTREAM id.
	downstream.setTaskResult(func(method string, params map[string]any) map[string]any {
		result := createTaskResult(params["taskId"].(string))
		result["resultType"] = "complete"
		return result
	})
	w = currentTaskHTTP(t, n, "tasks/get", map[string]any{"taskId": externalID})
	if w.Code != http.StatusOK {
		t.Fatalf("tasks/get status = %d body=%s", w.Code, w.Body.String())
	}
	env := decodeJSON(t, w)
	if env["error"] != nil {
		t.Fatalf("tasks/get error = %#v", env["error"])
	}
	polled := env["result"].(map[string]any)
	if polled["taskId"] != externalID {
		t.Fatalf("the caller must see its own id back, got %#v", polled["taskId"])
	}
	var forwarded map[string]any
	for _, call := range downstream.seen() {
		if call.Method == "tasks/get" {
			forwarded = call.Params
		}
	}
	if forwarded == nil {
		t.Fatal("tasks/get was never forwarded downstream")
	}
	if forwarded["taskId"] != "downstream-1" {
		t.Fatalf("forwarded taskId = %#v, want the downstream id", forwarded["taskId"])
	}

	// 5. The autoscaler signal exists, with the task counted against the server.
	w = doServe(t, n, http.MethodGet, "/metrics", "", nil)
	metricsBody := w.Body.String()
	if !strings.Contains(metricsBody, `mcp_active_tasks{server_id="srv-1"} 1`) {
		t.Fatalf("mcp_active_tasks missing or wrong:\n%s", metricsBody)
	}
}

// TestTasksExtensionNotDeclaredWithoutATaskServer pins the other half: declaring
// the extension while no visible server supports it would make callers send the
// capability and then receive inline results they cannot poll.
func TestTasksExtensionNotDeclaredWithoutATaskServer(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(c *config.Config) { c.TaskSecret = "task-secret" })
	downstream := newFakeDownstream(t)
	registerServer(t, n, "srv-1", downstream, true)

	w := doServe(t, n, http.MethodPost, "/mcp/srv-1",
		`{"jsonrpc":"2.0","id":1,"method":"initialize"}`, nil)
	capabilities := decodeJSON(t, w)["result"].(map[string]any)["capabilities"].(map[string]any)
	if _, declared := capabilities["extensions"]; declared {
		t.Fatalf("a legacy downstream must not produce a tasks declaration: %#v", capabilities)
	}
}

// TestToolsCallWithTaskResultWithoutNegotiatedSupport pins the protocol guard:
// a downstream that returns a task to a caller which never declared the
// capability must produce an error rather than an id the caller cannot use.
func TestToolsCallWithTaskResultWithoutNegotiatedSupport(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(c *config.Config) { c.TaskSecret = "task-secret" })
	downstream := newFakeDownstream(t)
	downstream.setHandshake("2026-07-28", tasksInitializeCapabilities())
	downstream.setToolsCallResult(createTaskResult("downstream-1"))
	registerServer(t, n, "srv-1", downstream, true)

	// No client capability in _meta.
	w := doServe(t, n, http.MethodPost, "/mcp/srv-1",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, nil)
	env := decodeJSON(t, w)
	errObj, ok := env["error"].(map[string]any)
	if !ok {
		t.Fatalf("want a protocol error, got %s", w.Body.String())
	}
	if msg, _ := errObj["message"].(string); !strings.Contains(msg, "without negotiated Tasks support") {
		t.Fatalf("error message = %q", msg)
	}
}

// TestDepartedReplicaTasksAreFailed pins the replica-leaves path. A task lives in
// the process memory of the replica that created it, so once the Manager stops
// publishing that Pod nothing can finish its tasks: they have to be failed, both
// to unblock the callers polling them and to stop them inflating the autoscaler's
// backlog after a scale-down.
func TestDepartedReplicaTasksAreFailed(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(c *config.Config) { c.TaskStoreEnabled = true })

	// A task bound to a replica that is about to disappear.
	record := &contracts.TaskRecord{
		TaskID: "downstream-1", SourceServerID: "srv-1", PodID: "pod-a",
		OwnerHash: routing.TaskOwnerHash(&contracts.UserContext{Subject: "dev-user", Issuer: "development"}),
		Status:    contracts.TaskStatusWorking,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano),
	}
	if err := n.tasks.Set(context.Background(), record); err != nil {
		t.Fatalf("seed task: %v", err)
	}

	downstream := newFakeDownstream(t)
	podA := newFakeDownstream(t)
	document := &contracts.RoutesDocument{
		Version:      1,
		ClaimMapping: identity.DefaultClaimMapping(),
		Grants:       allAccess(),
		Servers: map[string]contracts.RouteServerEntry{
			"srv-1": {
				DisplayName: "srv-1", URL: downstream.srv.URL, Transport: "http", Expose: true,
				Pods: []contracts.RoutePodEntry{{PodID: "pod-a", URL: podA.srv.URL, Status: "ready"}},
			},
		},
	}
	if err := n.applySnapshot(document); err != nil {
		t.Fatalf("applySnapshot: %v", err)
	}

	// The replica is gone from the next snapshot: pod-a is no longer published.
	document.Servers["srv-1"] = contracts.RouteServerEntry{
		DisplayName: "srv-1", URL: downstream.srv.URL, Transport: "http", Expose: true,
	}
	if err := n.applySnapshot(document); err != nil {
		t.Fatalf("applySnapshot: %v", err)
	}

	stored, err := n.tasks.Get(context.Background(), "downstream-1", "srv-1")
	if err != nil {
		t.Fatalf("task lookup: %v", err)
	}
	if stored == nil {
		t.Fatal("the task record disappeared")
	}
	if stored.Status != contracts.TaskStatusFailed {
		t.Fatalf("status = %q, want failed", stored.Status)
	}
	if !strings.Contains(stored.Error, "replica") {
		t.Fatalf("error = %q, want it to name the departed replica", stored.Error)
	}
}

// TestDrainingReplicaTasksSurvive is the control for the test above: a replica
// that is merely draining is still published and must keep its tasks.
func TestDrainingReplicaTasksSurvive(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(c *config.Config) { c.TaskStoreEnabled = true })

	record := &contracts.TaskRecord{
		TaskID: "downstream-1", SourceServerID: "srv-1", PodID: "pod-a",
		Status:    contracts.TaskStatusWorking,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano),
	}
	if err := n.tasks.Set(context.Background(), record); err != nil {
		t.Fatalf("seed task: %v", err)
	}

	downstream := newFakeDownstream(t)
	podA := newFakeDownstream(t)
	document := &contracts.RoutesDocument{
		Version:      1,
		ClaimMapping: identity.DefaultClaimMapping(),
		Grants:       allAccess(),
		Servers: map[string]contracts.RouteServerEntry{
			"srv-1": {
				DisplayName: "srv-1", URL: downstream.srv.URL, Transport: "http", Expose: true,
				Pods: []contracts.RoutePodEntry{{PodID: "pod-a", URL: podA.srv.URL, Status: "draining"}},
			},
		},
	}
	if err := n.applySnapshot(document); err != nil {
		t.Fatalf("applySnapshot: %v", err)
	}
	// Still published, now draining.
	if err := n.applySnapshot(document); err != nil {
		t.Fatalf("applySnapshot: %v", err)
	}

	stored, err := n.tasks.Get(context.Background(), "downstream-1", "srv-1")
	if err != nil || stored == nil {
		t.Fatalf("task lookup: %v %v", stored, err)
	}
	if stored.Status != contracts.TaskStatusWorking {
		t.Fatalf("status = %q, want the task left alone while the replica drains", stored.Status)
	}
}
