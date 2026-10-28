package registry

import (
	"encoding/json"
	"testing"
)

func TestSDKParsesMultipleSSEEvents(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	fake.setRPCOverride(func(method string, id any, params map[string]any) (any, *jsonRPCError, string) {
		if method != "tools/call" {
			return nil, nil, ""
		}
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"value": "matching"}})
		return nil, nil, ": keepalive\n\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{}}\n\ndata: " + string(body) + "\n\n"
	})
	registry := New()
	defer registry.CloseAll()
	if err := registry.Reload(t.Context(), "app", RouteConfig{URL: fake.srv.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	result, err := registry.RawRequest(t.Context(), "app", "", "tools/call", nil, 3)
	if err != nil {
		t.Fatal(err)
	}
	if result.(map[string]any)["value"] != "matching" {
		t.Fatalf("result = %#v", result)
	}
}
