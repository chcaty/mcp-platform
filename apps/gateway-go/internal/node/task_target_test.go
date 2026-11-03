package node

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/mcptasks"
)

func completedTaskSnapshot(id, content string) map[string]any {
	result := createTaskResult(id)
	result["resultType"] = "complete"
	result["status"] = "completed"
	result["result"] = map[string]any{"content": []any{map[string]any{"type": "text", "text": content}}}
	return result
}

func TestTaskTokenDoesNotCrossSingleURLReplacement(t *testing.T) {
	n := newTestNode(t, nil)
	first, replacement := newFakeDownstream(t), newFakeDownstream(t)
	for _, peer := range []*fakeDownstream{first, replacement} {
		peer.setHandshake(mcptasks.SpecVersion, tasksInitializeCapabilities())
	}
	first.setToolsCallResult(createTaskResult("local-task-1"))
	replacement.setTaskResult(func(string, map[string]any) map[string]any {
		return completedTaskSnapshot("local-task-1", "replacement process task")
	})
	registerServer(t, n, "srv-1", first, true)
	created := rpcResult(t, decodeJSON(t, currentTaskHTTP(t, n, "tools/call", map[string]any{"name": "echo"})))
	token := created["taskId"].(string)
	if err := n.reg.Reload(context.Background(), "srv-1", registry.RouteConfig{URL: replacement.srv.URL, Transport: "http", Expose: true, Enabled: true, CapabilityRevision: "new-process"}); err != nil {
		t.Fatal(err)
	}
	response := decodeJSON(t, currentTaskHTTP(t, n, mcptasks.MethodGet, map[string]any{"taskId": token}))
	if response["error"] == nil {
		encoded, _ := json.Marshal(response)
		t.Fatalf("old task token read the replacement process's task: %s", encoded)
	}
}

func TestCompletedTaskSnapshotSurvivesReplicaRemoval(t *testing.T) {
	n := newTestNode(t, nil)
	peer := newFakeDownstream(t)
	peer.setHandshake(mcptasks.SpecVersion, tasksInitializeCapabilities())
	peer.setToolsCallResult(createTaskResult("completed-task"))
	peer.setTaskResult(func(string, map[string]any) map[string]any {
		return completedTaskSnapshot("completed-task", "stored final result")
	})
	registerServer(t, n, "srv-1", peer, true)
	config := registry.RouteConfig{URL: peer.srv.URL, Transport: "http", Expose: true, Enabled: true, Pods: []contracts.RoutePodEntry{{PodID: "old-pod", URL: peer.srv.URL, Status: "ready"}}}
	if err := n.reg.Reload(t.Context(), "srv-1", config); err != nil {
		t.Fatal(err)
	}
	created := rpcResult(t, decodeJSON(t, currentTaskHTTP(t, n, "tools/call", map[string]any{"name": "echo"})))
	token := created["taskId"].(string)
	rpcResult(t, decodeJSON(t, currentTaskHTTP(t, n, mcptasks.MethodGet, map[string]any{"taskId": token})))
	authenticated, err := n.authenticator.Authenticate(t.Context(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	route, err := n.taskTokens.Decode(token, authenticated.User)
	if err != nil || route.PodID != "old-pod" {
		t.Fatalf("task is not pinned to old pod: %+v, %v", route, err)
	}
	record, err := n.tasks.Get(t.Context(), route.RecordKey(), "srv-1")
	if err != nil || record == nil || record.Status != contracts.TaskStatusCompleted || record.Result == nil {
		t.Fatalf("completed snapshot was not persisted: %+v, %v", record, err)
	}
	config.Pods = []contracts.RoutePodEntry{{PodID: "new-pod", URL: peer.srv.URL, Status: "ready"}}
	if err := n.reg.Reload(t.Context(), "srv-1", config); err != nil {
		t.Fatal(err)
	}
	response := decodeJSON(t, currentTaskHTTP(t, n, mcptasks.MethodGet, map[string]any{"taskId": token}))
	if response["error"] != nil {
		encoded, _ := json.Marshal(response)
		t.Fatalf("completed snapshot unavailable after owning replica left: %s", encoded)
	}
}

func TestOversizedTaskCannotIssueUnusableToken(t *testing.T) {
	n := newTestNode(t, nil)
	peer := newFakeDownstream(t)
	peer.setHandshake(mcptasks.SpecVersion, tasksInitializeCapabilities())
	peer.setToolsCallResult(createTaskResult(strings.Repeat("task", 4096)))
	registerServer(t, n, "srv-1", peer, true)
	response := decodeJSON(t, currentTaskHTTP(t, n, "tools/call", map[string]any{"name": "echo"}))
	if response["error"] == nil {
		t.Fatalf("oversized downstream ID produced an unusable token: %+v", response)
	}
}
func TestCancellationAcknowledgementKeepsTaskActive(t *testing.T) {
	n := newTestNode(t, nil)
	peer := newFakeDownstream(t)
	peer.setHandshake(mcptasks.SpecVersion, tasksInitializeCapabilities())
	peer.setToolsCallResult(createTaskResult("still-running"))
	peer.setTaskResult(func(method string, _ map[string]any) map[string]any {
		if method == mcptasks.MethodCancel {
			return map[string]any{"resultType": "complete"}
		}
		result := createTaskResult("still-running")
		result["resultType"] = "complete"
		return result
	})
	registerServer(t, n, "srv-1", peer, true)
	created := rpcResult(t, decodeJSON(t, currentTaskHTTP(t, n, "tools/call", map[string]any{"name": "echo"})))
	token := created["taskId"].(string)
	rpcResult(t, decodeJSON(t, currentTaskHTTP(t, n, mcptasks.MethodCancel, map[string]any{"taskId": token})))
	get := rpcResult(t, decodeJSON(t, currentTaskHTTP(t, n, mcptasks.MethodGet, map[string]any{"taskId": token})))
	if get["status"] != contracts.TaskStatusWorking {
		t.Fatalf("fixture unexpectedly stopped the task: %+v", get)
	}
	counts, err := n.tasks.CountActiveByServer(t.Context())
	if err != nil || counts["srv-1"] != 1 {
		t.Fatalf("cancel ACK removed a still-working task from load accounting: %+v, %v", counts, err)
	}
}

func TestTaskRuntimeTargetSurvivesAnotherGateway(t *testing.T) {
	first, second := newTestNode(t, nil), newTestNode(t, nil)
	peer := newFakeDownstream(t)
	peer.setHandshake(mcptasks.SpecVersion, tasksInitializeCapabilities())
	peer.setToolsCallResult(createTaskResult("shared-task"))
	peer.setTaskResult(func(string, map[string]any) map[string]any {
		result := createTaskResult("shared-task")
		result["resultType"] = "complete"
		return result
	})
	for _, node := range []*Node{first, second} {
		registerServer(t, node, "srv-1", peer, true)
	}
	created := rpcResult(t, decodeJSON(t, currentTaskHTTP(t, first, "tools/call", map[string]any{"name": "echo"})))
	token := created["taskId"].(string)
	response := rpcResult(t, decodeJSON(t, currentTaskHTTP(t, second, mcptasks.MethodGet, map[string]any{"taskId": token})))
	if response["status"] != contracts.TaskStatusWorking {
		t.Fatalf("another Gateway could not route an issued task without its local row: %+v", response)
	}
}

func TestLegacyTaskRoutesNeedTargetProof(t *testing.T) {
	for _, podID := range []string{"", "owner-pod"} {
		t.Run("pod="+podID, func(t *testing.T) {
			n := newTestNode(t, nil)
			peer := newFakeDownstream(t)
			config := registry.RouteConfig{URL: peer.srv.URL, Transport: "http", Enabled: true, Expose: true}
			if podID != "" {
				config.Pods = []contracts.RoutePodEntry{{PodID: podID, URL: peer.srv.URL, Status: "ready"}}
			}
			if err := n.reg.Reload(t.Context(), "srv-1", config); err != nil {
				t.Fatal(err)
			}
			setDocument(n, allAccess())
			route := defaultRoute()
			route.PodID = podID
			// Encode directly: this intentionally represents a token from before
			// target binding, without the new mintTaskToken fixture helper.
			token, err := n.taskTokens.Encode(route, testUser())
			if err != nil {
				t.Fatal(err)
			}
			response := runTask(t, n, mcptasks.MethodGet, fmt.Sprintf(`{"taskId":%q}`, token), testUser(), "legacy")
			if podID != "" {
				if rpcResult(t, response)["status"] != contracts.TaskStatusWorking {
					t.Fatalf("legacy replica pin stopped routing: %+v", response)
				}
			} else if rpcError(t, response)["code"] != float64(-32000) || len(peer.seenMethod(mcptasks.MethodGet)) != 0 {
				t.Fatalf("unverifiable legacy route reached the current runtime: %+v", response)
			}
		})
	}
}

func TestCachedTerminalTaskRetainsCurrentAuthorizationChecks(t *testing.T) {
	n := newTestNode(t, nil)
	setDocument(n, allAccess())
	owner := testUser()
	seedTaskRecord(t, n, "down-1", "srv-1", "", contracts.TaskStatusCompleted, owner, completedTaskSnapshot("down-1", "saved result"))
	// A legacy token can still read its owned terminal snapshot even after the
	// source disappears; only forwarding requires a current target connection.
	token, err := n.taskTokens.Encode(defaultRoute(), owner)
	if err != nil {
		t.Fatal(err)
	}
	result := rpcResult(t, runTask(t, n, mcptasks.MethodGet, fmt.Sprintf(`{"taskId":%q}`, token), owner, "cached"))
	if result["status"] != contracts.TaskStatusCompleted {
		t.Fatalf("cached result unavailable: %+v", result)
	}
	stranger := *owner
	stranger.Subject = "another-owner"
	foreignToken, err := n.taskTokens.Encode(defaultRoute(), &stranger)
	if err != nil {
		t.Fatal(err)
	}
	if rpcError(t, runTask(t, n, mcptasks.MethodGet, fmt.Sprintf(`{"taskId":%q}`, foreignToken), &stranger, "foreign"))["message"] != "Task not found" {
		t.Fatal("terminal cache bypassed stored owner binding")
	}
	setDocument(n, nil)
	if rpcError(t, runTask(t, n, mcptasks.MethodGet, fmt.Sprintf(`{"taskId":%q}`, token), owner, "revoked"))["message"] == "" {
		t.Fatal("terminal cache bypassed current authorization")
	}
}

func TestTaskRevisionChangeAtSameURLRejectsActiveTask(t *testing.T) {
	n := newTestNode(t, nil)
	peer := newFakeDownstream(t)
	registerServerWithGrants(t, n, "srv-1", peer, allAccess())
	token := mintTaskToken(t, n, defaultRoute(), testUser())
	if err := n.reg.Reload(t.Context(), "srv-1", registry.RouteConfig{URL: peer.srv.URL, Transport: "http", Enabled: true, Expose: true, CapabilityRevision: "replacement"}); err != nil {
		t.Fatal(err)
	}
	response := runTask(t, n, mcptasks.MethodGet, fmt.Sprintf(`{"taskId":%q}`, token), testUser(), "changed")
	if rpcError(t, response)["message"] != "MCP task runtime target changed" || len(peer.seenMethod(mcptasks.MethodGet)) != 0 {
		t.Fatalf("same-address runtime replacement received an old task: %+v", response)
	}
}
