package node

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/routing"
	"github.com/mcp-platform/mcptasks"
)

func TestTaskListenAcrossGatewayNodesMatchesTaskGet(t *testing.T) {
	first := newTestNode(t, nil)
	second := newTestNode(t, nil)
	peer := newFakeDownstream(t)
	peer.setHandshake(mcptasks.SpecVersion, tasksInitializeCapabilities())
	peer.setToolsCallResult(createTaskResult("downstream-task"))
	registerServer(t, first, "srv-1", peer, true)
	registerServer(t, second, "srv-1", peer, true)
	created := rpcResult(t, decodeJSON(t, currentTaskHTTP(t, first, "tools/call", map[string]any{"name": "echo"})))
	token := created["taskId"].(string)

	terminal := createTaskResult("downstream-task")
	terminal["resultType"] = "complete"
	terminal["status"] = "completed"
	terminal["result"] = map[string]any{"content": []any{map[string]any{"type": "text", "text": "done"}}}
	peer.setTaskResult(func(string, map[string]any) map[string]any { return terminal })
	get := rpcResult(t, decodeJSON(t, currentTaskHTTP(t, second, mcptasks.MethodGet, map[string]any{"taskId": token})))
	listen := currentTaskHTTP(t, second, "subscriptions/listen", map[string]any{
		"notifications": map[string]any{"taskIds": []string{token}},
	})
	if got := listen.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("listen content type = %q; body = %s", got, listen.Body.String())
	}
	frames := []map[string]any{}
	for _, line := range strings.Split(listen.Body.String(), "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var frame map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &frame); err != nil {
			t.Fatal(err)
		}
		frames = append(frames, frame)
	}
	if len(frames) != 3 || frames[0]["method"] != "notifications/subscriptions/acknowledged" ||
		frames[1]["method"] != mcptasks.NotificationMethod {
		t.Fatalf("unexpected task frames: %#v", frames)
	}
	got := frames[1]["params"].(map[string]any)
	for key, value := range get {
		if key == "resultType" {
			continue
		}
		want, _ := json.Marshal(value)
		actual, _ := json.Marshal(got[key])
		if string(actual) != string(want) {
			t.Fatalf("notification %s = %s, tasks/get = %s", key, actual, want)
		}
	}
	if got["taskId"] != token || got["taskId"] == "downstream-task" {
		t.Fatalf("downstream task ID escaped: %#v", got)
	}
}

func TestTaskListenRejectsForeignOwnerWithoutPartialAck(t *testing.T) {
	n := newTestNode(t, nil)
	peer := newFakeDownstream(t)
	peer.setHandshake(mcptasks.SpecVersion, tasksInitializeCapabilities())
	peer.setToolsCallResult(createTaskResult("owned-downstream"))
	registerServer(t, n, "srv-1", peer, true)
	created := rpcResult(t, decodeJSON(t, currentTaskHTTP(t, n, "tools/call", map[string]any{"name": "echo"})))
	owned := created["taskId"].(string)
	foreign, err := n.taskTokens.Encode(routing.TaskRoute{
		SourceServerID: "srv-1", DownstreamTaskID: "foreign-downstream",
		AuthorizationID: "srv-1", AuditServerID: "srv-1", Generation: "v2",
	}, &contracts.UserContext{Issuer: "https://issuer", Subject: "someone-else"})
	if err != nil {
		t.Fatal(err)
	}
	listen := currentTaskHTTP(t, n, "subscriptions/listen", map[string]any{
		"notifications": map[string]any{"taskIds": []string{owned, foreign}},
	})
	if strings.Contains(listen.Body.String(), "subscriptions/acknowledged") ||
		strings.Contains(listen.Body.String(), owned) ||
		listen.Header().Get("Content-Type") == "text/event-stream" {
		t.Fatalf("partial subscription leaked task: %s", listen.Body.String())
	}
	if decodeJSON(t, listen)["error"] == nil {
		t.Fatalf("foreign token was accepted: %s", listen.Body.String())
	}
}

func TestTaskListenClosesOldPolicyGeneration(t *testing.T) {
	n := newTestNode(t, nil)
	peer := newFakeDownstream(t)
	if err := n.applySnapshot(generationDoc(peer.srv.URL, allAccess())); err != nil {
		t.Fatal(err)
	}
	oldStop := n.published.view.taskListenPolicyStop
	if err := n.applySnapshot(generationDoc(peer.srv.URL, nil)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-oldStop:
	default:
		t.Fatal("policy update did not end old task subscriptions")
	}
	select {
	case <-n.published.view.taskListenPolicyStop:
		t.Fatal("new policy subscriptions already stopped")
	default:
	}
}
