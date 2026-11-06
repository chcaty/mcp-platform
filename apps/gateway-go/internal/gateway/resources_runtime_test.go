package gateway

import (
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/gateway/internal/resourcestore"
)

func TestServerOnlyResourceOwnershipCannotChooseAPod(t *testing.T) {
	first, second := newFakeDownstream(t), newFakeDownstream(t)
	h, reg := newHarness(t, first, allAccess)
	h.learned = resourcestore.NewMemory()
	const dynamic = "generated://legacy-report"
	for _, uri := range []string{dynamic, "res://doc"} {
		entry := contracts.LearnedResourceEntry{Key: contracts.LearnedResourceKey(testUser(), uri, h.resourceScope()), ServerID: "srv-1"}
		if err := h.learned.Remember(t.Context(), []contracts.LearnedResourceEntry{entry}); err != nil {
			t.Fatal(err)
		}
	}
	read := func(uri string) map[string]any {
		_, response := doServe(t, h, "resources/read", `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"`+uri+`"}}`, testUser(), "read", "srv-1")
		return response
	}
	if response := read(dynamic); response["error"] != nil {
		t.Fatalf("legacy single-URL read failed: %v", response)
	}
	pods := []contracts.RoutePodEntry{{PodID: "a", URL: first.srv.URL, Status: "ready"}, {PodID: "b", URL: second.srv.URL, Status: "ready"}}
	for _, available := range [][]contracts.RoutePodEntry{pods, pods[1:]} {
		if err := reg.Reload(t.Context(), "srv-1", registry.RouteConfig{Enabled: true, Expose: true, Pods: available}); err != nil {
			t.Fatal(err)
		}
		before := len(first.seen("resources/read")) + len(second.seen("resources/read"))
		if response := read(dynamic); response["error"] == nil || len(first.seen("resources/read"))+len(second.seen("resources/read")) != before {
			t.Errorf("server-only owner reached a pod: %v", response)
		}
		if response := read("res://doc"); response["error"] != nil {
			t.Fatalf("declared resource was blocked: %v", response)
		}
	}
}

func TestGeneratedResourceKeepsItsProducingReplicaAcrossGateways(t *testing.T) {
	for _, selected := range []bool{false, true} {
		t.Run(map[bool]string{false: "default replica", true: "selected replica"}[selected], func(t *testing.T) {
			first, producer, replacement := newFakeDownstream(t), newFakeDownstream(t), newFakeDownstream(t)
			const uri = "generated://report"
			producer.setToolResult("echo", map[string]any{"content": []any{map[string]any{"type": "resource_link", "uri": uri}}})
			h, reg := newHarness(t, first, allAccess)
			config := registry.RouteConfig{Enabled: true, Expose: true, Pods: []contracts.RoutePodEntry{
				{PodID: "b", URL: producer.srv.URL, Status: "ready"}, {PodID: "a", URL: first.srv.URL, Status: "ready"},
			}}
			if err := reg.Reload(t.Context(), "srv-1", config); err != nil {
				t.Fatal(err)
			}
			shared := resourcestore.NewMemory()
			h.learned = resourcestore.NewLayered(resourcestore.NewMemory(), shared)
			if selected {
				h.tasks.SelectPod = func(string) string { return "b" }
				h.tasks.SpreadStatelessCalls = true
			}
			if _, result := doServe(t, h, "", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, testUser(), "produce", "srv-1"); result["error"] != nil {
				t.Fatalf("produce=%v", result)
			}
			other, otherRegistry := newHarness(t, first, allAccess)
			other.learned = resourcestore.NewLayered(resourcestore.NewMemory(), shared)
			config.Pods[0], config.Pods[1] = config.Pods[1], config.Pods[0]
			if err := otherRegistry.Reload(t.Context(), "srv-1", config); err != nil {
				t.Fatal(err)
			}
			read := func() map[string]any {
				_, result := doServe(t, other, "", `{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"`+uri+`"}}`, testUser(), "read", "srv-1")
				return result
			}
			if result := read(); result["error"] != nil {
				t.Fatalf("cross-Gateway read=%v", result)
			}
			if len(first.seen("resources/read")) != 0 || len(producer.seen("resources/read")) != 1 {
				t.Fatal("resource read left its producing replica")
			}
			config.Pods[1].URL = replacement.srv.URL
			if err := otherRegistry.Reload(t.Context(), "srv-1", config); err != nil {
				t.Fatal(err)
			}
			if result := read(); result["error"] == nil {
				t.Fatal("replacement reused the producing replica ID")
			}
			config.Pods = config.Pods[:1]
			if err := otherRegistry.Reload(t.Context(), "srv-1", config); err != nil {
				t.Fatal(err)
			}
			if result := read(); result["error"] == nil {
				t.Fatal("removed producer fell back to another replica")
			}
			if len(first.seen("resources/read")) != 0 || len(replacement.seen("resources/read")) != 0 {
				t.Fatal("stale resource reached another runtime")
			}
		})
	}
}

func TestGeneratedResourceRejectsMultipleProducingRuntimes(t *testing.T) {
	first, second := newFakeDownstream(t), newFakeDownstream(t)
	for _, peer := range []*fakeDownstream{first, second} {
		peer.setToolResult("echo", map[string]any{"content": []any{map[string]any{"type": "resource_link", "uri": "generated://same"}}})
	}
	h, reg := newHarness(t, first, allAccess)
	if err := reg.Reload(t.Context(), "srv-1", registry.RouteConfig{Enabled: true, Expose: true, Pods: []contracts.RoutePodEntry{
		{PodID: "a", URL: first.srv.URL, Status: "ready"}, {PodID: "b", URL: second.srv.URL, Status: "ready"},
	}}); err != nil {
		t.Fatal(err)
	}
	selected := "a"
	h.tasks.SelectPod = func(string) string { return selected }
	h.tasks.SpreadStatelessCalls = true
	for _, pod := range []string{"a", "b"} {
		selected = pod
		if _, response := doServe(t, h, "", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, testUser(), "produce", "srv-1"); response["error"] != nil {
			t.Fatal(response)
		}
	}
	_, response := doServe(t, h, "", `{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"generated://same"}}`, testUser(), "read", "srv-1")
	if problem, ok := response["error"].(map[string]any); !ok || !strings.Contains(problem["message"].(string), "ambiguous resource-producing runtimes") {
		t.Fatalf("ambiguous read=%v", response)
	}
	if len(first.seen("resources/read"))+len(second.seen("resources/read")) != 0 {
		t.Fatal("ambiguous read executed downstream")
	}
}
