package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/gateway/internal/routing"
)

func serveTestPublication(t *testing.T, h *Handler, publication contracts.RouteToolPublication, id, method, params string, internalManager bool) map[string]any {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/mcp/publish/"+id, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServePublication(w, r, testUser(), "verified-request", id, publication, internalManager)
	var result map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("status=%d body=%s: %v", w.Code, w.Body.String(), err)
	}
	return result
}

func TestPublicationResourcesAreBoundAndLearnedWithinThePublication(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	downstream.setTools([]map[string]any{{"name": "echo", "inputSchema": map[string]any{"type": "object"}, "annotations": map[string]any{"readOnlyHint": true}, "outputSchema": map[string]any{"type": "object"}, "_meta": map[string]any{"ui": map[string]any{"resourceUri": "ui://selected?build=current"}}}})
	h, reg := newHarness(t, downstream, allAccess)
	source := reg.Get("srv-1").Tools[0].Descriptor
	descriptor := map[string]any{}
	for key, value := range source {
		descriptor[key] = value
	}
	descriptor["name"] = "alias"
	sum := sha256.Sum256([]byte(contracts.CanonicalJSON(source)))
	pub := contracts.RouteToolPublication{Revision: 1, Tools: []contracts.ToolPublicationBinding{{ExposedName: "alias", SourceServerID: "srv-1", SourceToolName: "echo", Descriptor: descriptor, DescriptorSHA256: hex.EncodeToString(sum[:])}}}
	request := func(id, method, params string) map[string]any {
		return serveTestPublication(t, h, pub, id, method, params, false)
	}
	for _, method := range []string{"resources/list", "prompts/list"} {
		response := request("selected", method, `{}`)
		key := "resources"
		if method == "prompts/list" {
			key = "prompts"
		}
		if len(response["result"].(map[string]any)[key].([]any)) != 0 {
			t.Fatalf("%s leaked source capabilities: %#v", method, response)
		}
	}
	for _, uri := range []string{"ui://selected?build=old", "ui://selected"} {
		response := request("selected", "resources/read", `{"uri":"`+uri+`"}`)
		if response["error"] != nil {
			t.Fatalf("bound App resource %s: %#v", uri, response)
		}
	}
	for _, uri := range []string{"res://doc", "ui://unselected"} {
		if response := request("selected", "resources/read", `{"uri":"`+uri+`"}`); response["error"] == nil {
			t.Fatalf("unbound resource accepted: %s", uri)
		}
	}
	if response := request("selected", "prompts/get", `{"name":"greet"}`); response["error"] == nil {
		t.Fatal("publication exposed an unbound prompt")
	}
	downstream.setToolResult("echo", map[string]any{"content": []any{map[string]any{"type": "resource_link", "uri": "generated://only-selected"}}})
	if response := request("selected", "tools/call", `{"name":"alias"}`); response["error"] != nil {
		t.Fatalf("call=%#v", response)
	}
	if response := request("selected", "resources/read", `{"uri":"generated://only-selected"}`); response["error"] != nil {
		t.Fatalf("learned read=%#v", response)
	}
	if response := request("sibling", "resources/read", `{"uri":"generated://only-selected"}`); response["error"] == nil {
		t.Fatal("learned resource leaked between publication scopes")
	}
	_, aggregate := doServe(t, h, "resources/read", `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"generated://only-selected"}}`, testUser(), "req", "srv-1")
	if aggregate["error"] == nil {
		t.Fatal("publication resource leaked into aggregate scope")
	}
	listed := request("selected", "tools/list", `{}`)["result"].(map[string]any)["tools"].([]any)[0].(map[string]any)
	if listed["annotations"] == nil || listed["outputSchema"] == nil {
		t.Fatalf("descriptor fields lost: %#v", listed)
	}
	h.grants = func() []contracts.AccessGrant { return nil }
	if response := serveTestPublication(t, h, pub, "selected", "tools/list", `{}`, true); response["error"] != nil {
		t.Fatalf("manager inventory denied: %#v", response)
	}
	if response := serveTestPublication(t, h, pub, "selected", "tools/call", `{"name":"alias"}`, true); response["error"] == nil {
		t.Fatal("manager inventory bypass permitted execution")
	}
}

func TestPublicationTaskTokensAuthorizeThePublication(t *testing.T) {
	t.Parallel()
	codec := routing.NewTokenCodec([]string{"signing-key"})
	h := &Handler{tasks: TaskOptions{Tokens: codec}, publication: &publicationRoute{id: "selected"}}
	task := contracts.ParseCreateTaskResult(map[string]any{"resultType": "task", "lastUpdatedAt": "2026-10-01T00:00:00Z", "taskId": "downstream-task", "status": "working", "createdAt": "2026-10-01T00:00:00Z", "ttlMs": nil})
	if task == nil {
		t.Fatal("invalid task fixture")
	}
	result, message := h.issueTask(&registry.ServerSnapshot{ID: "private-source"}, task, "pod-a", true, testUser())
	if message != "" {
		t.Fatal(message)
	}
	route, err := codec.Decode(result["taskId"].(string), testUser())
	if err != nil {
		t.Fatal(err)
	}
	if route.AuthorizationID != "publication:selected" || route.AuditServerID != "selected" || route.SourceServerID != "private-source" {
		t.Fatalf("route=%#v", route)
	}
}
