package gateway

import (
	"context"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/registry"
)

func addRouteReviewServer(t *testing.T, reg *registry.Registry, downstream *fakeDownstream) {
	t.Helper()
	if err := reg.Reload(context.Background(), "srv-2", registry.RouteConfig{
		URL: downstream.srv.URL, Transport: "http", Expose: true, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAggregateRoutesRejectAmbiguityBeforeForwarding(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, method, params string
	}{
		{"tool call", "tools/call", `{"name":"echo"}`},
		{"tool list", "tools/list", `{}`},
		{"resource read", "resources/read", `{"uri":"res://doc"}`},
		{"resource list", "resources/list", `{}`},
		{"prompt get", "prompts/get", `{"name":"greet"}`},
		{"prompt list", "prompts/list", `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			first, second := newFakeDownstream(t), newFakeDownstream(t)
			h, reg := newHarness(t, first, allAccess)
			addRouteReviewServer(t, reg, second)
			body := `{"jsonrpc":"2.0","id":1,"method":"` + tc.method + `","params":` + tc.params + `}`
			beforeFirst, beforeSecond := len(first.seen(tc.method)), len(second.seen(tc.method))
			_, response := doServe(t, h, tc.method, body, testUser(), "review", "")
			errorResult, ok := response["error"].(map[string]any)
			if !ok || errorResult["code"] != float64(-32602) {
				t.Fatalf("expected InvalidParams: %#v", response)
			}
			message, _ := errorResult["message"].(string)
			for _, expected := range []string{"Ambiguous", "srv-1, srv-2", "/mcp/<serverId>"} {
				if !strings.Contains(message, expected) {
					t.Fatalf("missing %q in %q", expected, message)
				}
			}
			if len(first.seen(tc.method)) != beforeFirst || len(second.seen(tc.method)) != beforeSecond {
				t.Fatal("ambiguous request reached a downstream server")
			}
			// Explicit service selection remains usable despite aggregate conflicts.
			for _, id := range []string{"srv-1", "srv-2"} {
				_, direct := doServe(t, h, tc.method, body, testUser(), "direct", id)
				if direct["error"] != nil {
					t.Fatalf("direct %s: %#v", id, direct)
				}
			}
		})
	}
}

func TestAggregateRoutesOnlyConsiderVisibleServers(t *testing.T) {
	t.Parallel()
	first, second := newFakeDownstream(t), newFakeDownstream(t)
	h, reg := newHarness(t, first, func() []contracts.AccessGrant {
		return []contracts.AccessGrant{{SubjectType: "authenticated", SubjectID: "*", ServerID: "srv-1", Actions: []string{"discover", "call"}}}
	})
	addRouteReviewServer(t, reg, second)
	for _, tc := range []struct{ name, method, params string }{
		{"tool", "tools/call", `{"name":"echo"}`},
		{"resource", "resources/read", `{"uri":"res://doc"}`},
		{"prompt", "prompts/get", `{"name":"greet"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, response := doServe(t, h, tc.method, `{"jsonrpc":"2.0","id":1,"method":"`+tc.method+`","params":`+tc.params+`}`, testUser(), "visible", "")
			if response["error"] != nil || len(first.seen(tc.method)) != 1 || len(second.seen(tc.method)) != 0 {
				t.Fatalf("wrong visible route: %#v", response)
			}
		})
	}
}

func TestAggregateToolListIgnoresReservedNameCollisions(t *testing.T) {
	t.Parallel()
	first, second := newFakeDownstream(t), newFakeDownstream(t)
	second.setTools([]map[string]any{
		{"name": "other", "inputSchema": map[string]any{"type": "object"}},
		{"name": platformCurrentUserToolName, "inputSchema": map[string]any{"type": "object"}},
	})
	h, reg := newHarness(t, first, allAccess)
	addRouteReviewServer(t, reg, second)
	_, response := doServe(t, h, "tools/list", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`, testUser(), "reserved", "")
	if response["error"] != nil {
		t.Fatalf("reserved names must not create ambiguous downstream routes: %#v", response)
	}
	tools := response["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 3 {
		t.Fatalf("expected two source tools and one platform tool: %#v", tools)
	}
}

func TestResourceRoutesRejectDynamicAndAppAmbiguity(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, uri               string
		learnFirst, learnSecond bool
		app                     bool
	}{
		{name: "declared plus learned", uri: "res://doc", learnSecond: true},
		{name: "two learned owners", uri: "generated://file", learnFirst: true, learnSecond: true},
		{name: "App exact", uri: "ui://shared?build=current", app: true},
		{name: "App version fallback", uri: "ui://shared?build=old", app: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			first, second := newFakeDownstream(t), newFakeDownstream(t)
			if tc.app {
				for _, downstream := range []*fakeDownstream{first, second} {
					downstream.setTools([]map[string]any{{"name": "echo", "inputSchema": map[string]any{"type": "object"}, "_meta": map[string]any{"ui": map[string]any{"resourceUri": "ui://shared?build=current"}}}})
				}
			}
			// Only srv-1 declares res://doc, so the learned collision is essential.
			second.resources = []map[string]any{}
			h, reg := newHarness(t, first, allAccess)
			addRouteReviewServer(t, reg, second)
			for id, learn := range map[string]bool{"srv-1": tc.learnFirst, "srv-2": tc.learnSecond} {
				if learn {
					h.rememberLinkedResourcesFrom(t.Context(), testUser(), contracts.LearnedResourceOwner{ServerID: id}, map[string]any{"content": []any{map[string]any{"type": "resource_link", "uri": tc.uri}}}, "")
				}
			}
			_, response := doServe(t, h, "resources/read", `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"`+tc.uri+`"}}`, testUser(), "resource", "")
			if response["error"] == nil || !strings.Contains(response["error"].(map[string]any)["message"].(string), "Ambiguous") {
				t.Fatalf("expected ambiguity: %#v", response)
			}
			if len(first.seen("resources/read")) != 0 || len(second.seen("resources/read")) != 0 {
				t.Fatal("ambiguous resource read was forwarded")
			}
		})
	}
}

func TestEmptyCapabilityListsAreArrays(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		hidden bool
	}{
		{name: "no visible servers", hidden: true},
		{name: "visible server without capabilities"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			downstream := newFakeDownstream(t)
			downstream.resources, downstream.prompts = []map[string]any{}, []map[string]any{}
			grants := allAccess
			if tc.hidden {
				grants = func() []contracts.AccessGrant { return nil }
			}
			h, _ := newHarness(t, downstream, grants)
			for _, capability := range []string{"resources", "prompts"} {
				method := capability + "/list"
				_, response := doServe(t, h, method, `{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":{}}`, testUser(), "empty", "")
				result, ok := response["result"].(map[string]any)
				if !ok {
					t.Fatalf("unexpected response: %#v", response)
				}
				list, ok := result[capability].([]any)
				if !ok || len(list) != 0 {
					t.Fatalf("%s must be an empty array: %#v", capability, result)
				}
			}
		})
	}
}
