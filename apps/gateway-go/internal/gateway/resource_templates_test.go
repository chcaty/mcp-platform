package gateway

import (
	"net/http"
	"testing"
)

func TestResourceTemplateDiscoveryAndReadRouting(t *testing.T) {
	downstream := newFakeDownstream(t)
	downstream.setTemplates([]map[string]any{{
		"uriTemplate": "res://docs/{id}",
		"name":        "Document",
		"title":       "Parameterized document",
	}})
	h, reg := newHarness(t, downstream, allAccess)
	if got := reg.Get("srv-1").ResourceTemplates; len(got) != 1 || got[0].URITemplate != "res://docs/{id}" {
		t.Fatalf("discovered templates = %#v", got)
	}
	status, response := doServe(t, h, "resources/templates/list", `{"jsonrpc":"2.0","id":1,"method":"resources/templates/list"}`, testUser(), "templates", "srv-1")
	if status != http.StatusOK {
		t.Fatalf("list status=%d response=%#v", status, response)
	}
	items := response["result"].(map[string]any)["resourceTemplates"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["title"] != "Parameterized document" {
		t.Fatalf("template descriptors = %#v", items)
	}
	status, response = doServe(t, h, "resources/read", `{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"res://docs/42"}}`, testUser(), "read-template", "srv-1")
	if status != http.StatusOK || response["error"] != nil || len(downstream.seen("resources/read")) != 1 {
		t.Fatalf("expanded resource read status=%d response=%#v", status, response)
	}
}
