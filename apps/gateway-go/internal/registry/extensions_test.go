package registry

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestRawRequestKeepsUnknownExtensionCapabilities(t *testing.T) {
	fake := newFakeMCP(t)
	registry := New()
	defer registry.CloseAll()
	if err := registry.Reload(t.Context(), "app", RouteConfig{URL: fake.srv.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	meta := map[string]any{
		"vendor/trace": "kept",
		"io.modelcontextprotocol/clientCapabilities": map[string]any{
			"vendor/capability": true,
			"extensions":        map[string]any{"vendor/future": map[string]any{"version": "9"}},
		},
	}
	before, _ := json.Marshal(meta)
	if _, err := registry.RawRequestWith(t.Context(), "app", RawRequestOptions{Method: "tools/call", ID: 7, Params: map[string]any{"name": "app", "_meta": meta}, ClientAcceptsTasks: true}); err != nil {
		t.Fatal(err)
	}
	calls := fake.requestsFor("tools/call")
	gotMeta := calls[0].Params["_meta"].(map[string]any)
	caps := gotMeta["io.modelcontextprotocol/clientCapabilities"].(map[string]any)
	extensions := caps["extensions"].(map[string]any)
	if caps["vendor/capability"] != true || extensions["vendor/future"] == nil || gotMeta["vendor/trace"] != "kept" {
		t.Errorf("unknown capabilities lost: %#v", gotMeta)
	}
	if extensions["io.modelcontextprotocol/ui"] == nil || extensions["io.modelcontextprotocol/tasks"] == nil {
		t.Errorf("platform capabilities missing: %#v", extensions)
	}
	after, _ := json.Marshal(meta)
	if !reflect.DeepEqual(before, after) {
		t.Error("caller metadata mutated")
	}
}
