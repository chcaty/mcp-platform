package node

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/mcpmeta"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/mcptasks"
)

func TestCancelAckCannotAnswerTaskGet(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	registerServerWithGrants(t, n, "srv-1", downstream, allAccess())
	user := testUser()
	seedTaskRecord(t, n, "down-1", "srv-1", "", contracts.TaskStatusCancelled, user, map[string]any{"resultType": "complete"})
	token := mintTaskToken(t, n, defaultRoute(), user)
	result := rpcResult(t, runTask(t, n, mcptasks.MethodGet, fmt.Sprintf(`{"taskId":%q}`, token), user, "get"))
	if result["status"] != "working" || len(downstream.seenMethod(mcptasks.MethodGet)) != 1 {
		t.Fatalf("get returned cancellation ACK instead of a task snapshot: %+v", result)
	}
}

func TestTasksV2FollowupRequiresPerRequestCapability(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	peer := newFakeDownstream(t)
	peer.setHandshake(mcptasks.SpecVersion, tasksInitializeCapabilities())
	registerServerWithGrants(t, n, "srv-1", peer, allAccess())
	token := mintTaskToken(t, n, defaultRoute(), testUser())
	body := []byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tasks/get","params":{"taskId":%q}}`, token))
	ctx := mcpmeta.WithProtocolVersion(t.Context(), mcptasks.SpecVersion)
	var response map[string]any
	if err := json.Unmarshal(n.handleTaskRequest(ctx, body, testUser(), "get"), &response); err != nil {
		t.Fatal(err)
	}
	err := rpcError(t, response)
	data, _ := err["data"].(map[string]any)
	required, _ := data["requiredCapabilities"].(map[string]any)
	if err["code"] != float64(mcptasks.MissingCapabilityCode) || !mcptasks.HasServerCapability(required) {
		t.Fatalf("missing capability error lost requiredCapabilities: %+v", err)
	}
	if len(peer.seenMethod(mcptasks.MethodGet)) != 0 {
		t.Fatal("request without capability reached the downstream")
	}
}

func TestTerminalSnapshotCannotAnswerTaskMutation(t *testing.T) {
	t.Parallel()
	for _, method := range []string{mcptasks.MethodUpdate, mcptasks.MethodCancel} {
		t.Run(method, func(t *testing.T) {
			n := newTestNode(t, nil)
			downstream := newFakeDownstream(t)
			registerServerWithGrants(t, n, "srv-1", downstream, allAccess())
			user := testUser()
			seedTaskRecord(t, n, "down-1", "srv-1", "", contracts.TaskStatusCompleted, user, map[string]any{"taskId": "down-1", "status": "completed"})
			downstream.setTaskResult(func(string, map[string]any) map[string]any { return map[string]any{"resultType": "complete"} })
			token := mintTaskToken(t, n, defaultRoute(), user)
			result := rpcResult(t, runTask(t, n, method, fmt.Sprintf(`{"taskId":%q,"inputResponses":{}}`, token), user, "mutation"))
			if result["resultType"] != "complete" || len(downstream.seenMethod(method)) != 1 {
				t.Fatalf("mutation was answered with a cached snapshot: %+v", result)
			}
		})
	}
}

func TestTaskFollowupKeepsV2ClientCapability(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	downstream.protocolVersion = mcptasks.SpecVersion
	downstream.capabilities = mcptasks.ClientCapabilities()
	registerServerWithGrants(t, n, "srv-1", downstream, allAccess())
	token := mintTaskToken(t, n, defaultRoute(), testUser())
	rpcResult(t, runTask(t, n, mcptasks.MethodGet, fmt.Sprintf(`{"taskId":%q}`, token), testUser(), "get"))
	requests := downstream.seenMethod(mcptasks.MethodGet)
	if len(requests) != 1 || !mcptasks.HasClientCapability(requests[0].Params) {
		t.Fatalf("followup lost Tasks V2 capability: %+v", requests)
	}
}

func TestTaskTokenPinsReplicaWithoutStoreRecord(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	defaultPod, ownerPod := newFakeDownstream(t), newFakeDownstream(t)
	if err := n.reg.Reload(context.Background(), "srv-1", registry.RouteConfig{
		URL: defaultPod.srv.URL, Transport: "http", Enabled: true, Expose: true,
		Pods: []contracts.RoutePodEntry{{PodID: "p0", URL: defaultPod.srv.URL, Status: "ready"}, {PodID: "p1", URL: ownerPod.srv.URL, Status: "ready"}},
	}); err != nil {
		t.Fatal(err)
	}
	setDocument(n, allAccess())
	route := defaultRoute()
	route.PodID = "p1"
	token := mintTaskToken(t, n, route, testUser())
	rpcResult(t, runTask(t, n, mcptasks.MethodGet, fmt.Sprintf(`{"taskId":%q}`, token), testUser(), "get"))
	if len(ownerPod.seenMethod(mcptasks.MethodGet)) != 1 || len(defaultPod.seenMethod(mcptasks.MethodGet)) != 0 {
		t.Fatal("task without store record was sent to the wrong replica")
	}
}

func TestTaskRecordOnAnotherReplicaCannotAnswerOrChangeTask(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	p0, p1 := newFakeDownstream(t), newFakeDownstream(t)
	if err := n.reg.Reload(t.Context(), "srv-1", registry.RouteConfig{
		URL: p0.srv.URL, Transport: "http", Enabled: true, Expose: true,
		Pods: []contracts.RoutePodEntry{{PodID: "p0", URL: p0.srv.URL, Status: "ready"}, {PodID: "p1", URL: p1.srv.URL, Status: "ready"}},
	}); err != nil {
		t.Fatal(err)
	}
	setDocument(n, allAccess())
	seedTaskRecord(t, n, "down-1", "srv-1", "p0", contracts.TaskStatusCompleted, testUser(), map[string]any{"taskId": "down-1", "status": "completed"})
	route := defaultRoute()
	route.PodID = "p1"
	token := mintTaskToken(t, n, route, testUser())
	result := rpcResult(t, runTask(t, n, mcptasks.MethodGet, fmt.Sprintf(`{"taskId":%q}`, token), testUser(), "get"))
	if result["status"] != "working" || len(p1.seenMethod(mcptasks.MethodGet)) != 1 || len(p0.seenMethod(mcptasks.MethodGet)) != 0 {
		t.Fatalf("colliding task ID used another replica's snapshot: %+v", result)
	}
	record, err := n.taskStore().Get(t.Context(), "down-1", "srv-1")
	if err != nil || record == nil || record.PodID != "p0" || record.Status != contracts.TaskStatusCompleted {
		t.Fatalf("another replica's task record was overwritten: %+v, %v", record, err)
	}
}
