package node

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/gateway/internal/registry"
)

func testPublication(t *testing.T, n *Node, serverID, sourceName, exposedName string) contracts.RouteToolPublication {
	t.Helper()
	for _, tool := range n.reg.Get(serverID).Tools {
		if tool.Name != sourceName {
			continue
		}
		descriptor := make(map[string]any, len(tool.Descriptor))
		for key, value := range tool.Descriptor {
			descriptor[key] = value
		}
		descriptor["name"] = exposedName
		sum := sha256.Sum256([]byte(contracts.CanonicalJSON(tool.Descriptor)))
		return contracts.RouteToolPublication{DisplayName: "Published", Revision: 1, Tools: []contracts.ToolPublicationBinding{{ExposedName: exposedName, SourceServerID: serverID, SourceToolName: sourceName, Descriptor: descriptor, DescriptorSHA256: hex.EncodeToString(sum[:])}}}
	}
	t.Fatalf("tool %s not found", sourceName)
	return contracts.RouteToolPublication{}
}

func TestMalformedPublicationURLCannotReachAggregateMCP(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	source := newFakeDownstream(t)
	registerServer(t, n, "source", source, true)
	for _, path := range []string{"/mcp/publish", "/mcp/publish/", "/mcp/publish/selected/extra"} {
		w := doServe(t, n, http.MethodPost, path, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s returned %d, want 404", path, w.Code)
		}
	}
}

func TestPublicationTasksKeepPublicationAuthorizationAcrossPolling(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(c *config.Config) { c.TaskStoreEnabled = true; c.TaskSecret = "task-secret" })
	downstream := newFakeDownstream(t)
	downstream.setHandshake("2026-07-28", tasksInitializeCapabilities())
	downstream.setToolsCallResult(createTaskResult("publication-task"))
	registerServer(t, n, "private-source", downstream, false)
	publication := testPublication(t, n, "private-source", "echo", "published-echo")
	n.mu.Lock()
	n.document.Publications = map[string]contracts.RouteToolPublication{"selected": publication}
	n.document.Grants = []contracts.AccessGrant{{ServerID: "publication:selected", SubjectType: "authenticated", SubjectID: "*", Actions: []string{"discover", "call"}}}
	n.mu.Unlock()
	w := doServe(t, n, http.MethodPost, "/mcp/publish/selected", clientAcceptsTasksParams("published-echo"), nil)
	response := decodeJSON(t, w)
	if response["error"] != nil {
		t.Fatalf("task call=%#v", response)
	}
	token := response["result"].(map[string]any)["taskId"].(string)
	owner := &contracts.UserContext{Subject: "dev-user", Issuer: "development"}
	route, err := n.taskTokenCodec().Decode(token, owner)
	if err != nil {
		t.Fatal(err)
	}
	if route.AuthorizationID != "publication:selected" || route.AuditServerID != "selected" {
		t.Fatalf("route=%#v", route)
	}
	w = doServe(t, n, http.MethodPost, "/mcp/publish/selected", `{"jsonrpc":"2.0","id":2,"method":"tasks/get","params":{"taskId":"`+token+`"}}`, nil)
	if response = decodeJSON(t, w); response["error"] != nil {
		t.Fatalf("publication poll=%#v", response)
	}
	n.mu.Lock()
	n.document.Grants[0].Actions = []string{"discover"}
	n.mu.Unlock()
	w = doServe(t, n, http.MethodPost, "/mcp/publish/selected", `{"jsonrpc":"2.0","id":3,"method":"tasks/get","params":{"taskId":"`+token+`"}}`, nil)
	if response = decodeJSON(t, w); response["error"] == nil {
		t.Fatal("poll ignored publication grant revocation")
	}
}

func TestPublicationEndpointUsesBoundAliasesAndPublicationGrants(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	source := newFakeDownstream(t)
	registerServer(t, n, "private-source", source, false)
	other := newFakeDownstream(t)
	other.mu.Lock()
	other.tools = []map[string]any{{"name": "unbound", "inputSchema": map[string]any{"type": "object"}}}
	other.mu.Unlock()
	registerServer(t, n, "other", other, true)
	publication := testPublication(t, n, "private-source", "echo", "published-echo")
	n.mu.Lock()
	n.document.Publications = map[string]contracts.RouteToolPublication{"selected": publication}
	n.document.Grants = []contracts.AccessGrant{{ServerID: "publication:selected", SubjectType: "authenticated", SubjectID: "*", Actions: []string{"discover", "call"}}}
	n.mu.Unlock()
	request := func(method, params string) map[string]any {
		w := doServe(t, n, http.MethodPost, "/mcp/publish/selected", `{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
		return decodeJSON(t, w)
	}
	listed := request("tools/list", `{}`)
	tools := listed["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 2 || tools[0].(map[string]any)["name"] != "published-echo" {
		t.Fatalf("publication selection=%#v", tools)
	}
	if response := request("tools/call", `{"name":"published-echo"}`); response["error"] != nil {
		t.Fatalf("alias call=%#v", response)
	}
	source.mu.Lock()
	var forwarded bool
	for _, req := range source.requests {
		if req.Method == "tools/call" && req.Params["name"] == "echo" {
			forwarded = true
		}
	}
	source.mu.Unlock()
	if !forwarded {
		t.Fatal("alias did not address source tool")
	}
	for _, name := range []string{"echo", "unbound"} {
		response := request("tools/call", `{"name":"`+name+`"}`)
		if response["error"] == nil {
			t.Fatalf("unbound tool accepted: %s", name)
		}
	}
	n.mu.Lock()
	n.document.Grants[0].Actions = []string{"discover"}
	n.mu.Unlock()
	if response := request("tools/call", `{"name":"published-echo"}`); response["error"] == nil {
		t.Fatal("discover grant permitted call")
	}
	n.mu.Lock()
	n.document.Grants = []contracts.AccessGrant{{ServerID: "*", SubjectType: "authenticated", SubjectID: "*", Actions: []string{"call"}}}
	n.mu.Unlock()
	if response := request("tools/list", `{}`); response["error"] == nil {
		t.Fatal("call grant permitted discovery")
	}
	n.mu.Lock()
	n.document.Grants = []contracts.AccessGrant{{ServerID: "publication:selected", SubjectType: "authenticated", SubjectID: "*", Actions: []string{"discover", "call"}}}
	n.mu.Unlock()
	source.mu.Lock()
	source.tools[0]["description"] = "changed source descriptor"
	source.mu.Unlock()
	if err := n.reg.Reload(context.Background(), "private-source", registry.RouteConfig{URL: source.srv.URL, Transport: "http", Enabled: true, Expose: false}); err != nil {
		t.Fatal(err)
	}
	if response := request("tools/list", `{}`); response["error"] == nil || !strings.Contains(response["error"].(map[string]any)["message"].(string), "changed after publication") {
		t.Fatalf("drift response=%#v", response)
	}
}
