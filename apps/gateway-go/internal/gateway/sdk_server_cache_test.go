package gateway

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestModernRawResultsApplyPrivateCachePolicy(t *testing.T) {
	for _, method := range []string{"tools/list", "resources/list", "resources/templates/list", "prompts/list", "resources/read"} {
		t.Run(method, func(t *testing.T) {
			result, err := decodeSDKResult([]byte(`{"result":{"vendor/extra":{"preserved":true},"ttlMs":60000,"cacheScope":"public"}}`), "2026-07-28", method)
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var wire map[string]any
			if err := json.Unmarshal(encoded, &wire); err != nil {
				t.Fatal(err)
			}
			if wire["ttlMs"] != float64(0) || wire["cacheScope"] != "private" || wire["resultType"] != "complete" {
				t.Fatalf("identity-scoped response may be cached: %s", encoded)
			}
			if wire["vendor/extra"].(map[string]any)["preserved"] != true {
				t.Fatalf("vendor extension lost: %s", encoded)
			}
		})
	}
}

func TestRawResultCachePolicyDoesNotAlterTasksOrLegacy(t *testing.T) {
	for _, tc := range []struct{ version, method, body string }{
		{"2025-11-25", "resources/read", `{"ttlMs":60000,"cacheScope":"public"}`},
		{"2026-07-28", "tasks/get", `{"resultType":"complete","ttlMs":60000,"cacheScope":"public"}`},
		{"2026-07-28", "tools/call", `{"resultType":"task","ttlMs":60000,"cacheScope":"public"}`},
	} {
		result, err := decodeSDKResult([]byte(`{"result":`+tc.body+`}`), tc.version, tc.method)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		var before, after any
		if err := json.Unmarshal([]byte(tc.body), &before); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(encoded, &after); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("unrelated result modified: %s", encoded)
		}
	}
}
