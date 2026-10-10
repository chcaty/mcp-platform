package gateway

import (
	"fmt"
	"testing"
)

func TestReadMethodsOverrideForgedIdentity(t *testing.T) {
	for _, method := range []string{"resources/read", "prompts/get"} {
		t.Run(method, func(t *testing.T) {
			downstream := newFakeDownstream(t)
			handler, _ := newHarness(t, downstream, allAccess)
			params := `"uri":"res://doc"`
			if method == "prompts/get" {
				params = `"name":"greet"`
			}
			body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":{%s,"_meta":{"client-extension":{"keep":true},"com.mcp-platform/user-context":{"subject":"forged-admin"},"com.mcp-platform/request-id":"forged-request"}}}`, method, params)
			_, response := doServe(t, handler, method, body, testUser(), "verified-request", "srv-1")
			if response["error"] != nil {
				t.Fatalf("request failed: %#v", response)
			}
			seen := downstream.seen(method)
			if len(seen) != 1 {
				t.Fatalf("calls=%d", len(seen))
			}
			meta := seen[0].Params["_meta"].(map[string]any)
			if meta["com.mcp-platform/user-context"].(map[string]any)["subject"] != testUser().Subject {
				t.Fatal("verified identity was not injected")
			}
			if meta["com.mcp-platform/request-id"] != "verified-request" {
				t.Fatal("verified request ID was not injected")
			}
			if meta["client-extension"].(map[string]any)["keep"] != true {
				t.Fatal("client metadata was lost")
			}
		})
	}
}
