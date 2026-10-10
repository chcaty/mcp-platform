package registry

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestCapabilityListsFollowPages(t *testing.T) {
	for _, key := range []string{"tools", "resources", "prompts"} {
		t.Run(key, func(t *testing.T) {
			fake := newFakeMCP(t)
			calls := 0
			fake.setRPCOverride(func(method string, _ any, params map[string]any) (any, *jsonRPCError, string) {
				if method != key+"/list" {
					return nil, nil, ""
				}
				calls++
				if calls == 1 {
					if params["cursor"] != nil {
						t.Error("first request has a cursor")
					}
					return map[string]any{key: []any{}, "nextCursor": "next"}, nil, ""
				}
				if params["cursor"] != "next" {
					t.Errorf("cursor = %v", params["cursor"])
				}
				return map[string]any{key: []any{map[string]any{"name": "second", "uri": "res://second"}}}, nil, ""
			})
			r := New()
			defer r.CloseAll()
			conn := r.newPodConn("", fake.srv.URL, ConnectionReady)
			items, err := r.listMethod(context.Background(), conn, RouteConfig{URL: fake.srv.URL}, key+"/list", key, true)
			if err != nil || len(items) != 1 || calls != 2 {
				t.Fatalf("items=%v calls=%d err=%v", items, calls, err)
			}
		})
	}
}

func TestCapabilityPaginationRejectsIncompleteCollections(t *testing.T) {
	for _, mode := range []string{"cycle", "cursor-cycle", "invalid-cursor", "second-page-error", "unadvertised-second-page-error", "page-limit", "item-limit", "byte-limit"} {
		t.Run(mode, func(t *testing.T) {
			fake := newFakeMCP(t)
			calls := 0
			fake.setRPCOverride(func(method string, _ any, _ map[string]any) (any, *jsonRPCError, string) {
				if method != "tools/list" {
					return nil, nil, ""
				}
				calls++
				switch mode {
				case "invalid-cursor":
					return map[string]any{"tools": []any{}, "nextCursor": 42}, nil, ""
				case "second-page-error", "unadvertised-second-page-error":
					if calls == 2 {
						return nil, &jsonRPCError{Code: -32603, Message: "unavailable"}, ""
					}
				case "item-limit":
					items := make([]any, 10001)
					for i := range items {
						items[i] = map[string]any{"name": fmt.Sprint(i)}
					}
					return map[string]any{"tools": items}, nil, ""
				case "byte-limit":
					return map[string]any{"tools": []any{map[string]any{"name": "large", "description": strings.Repeat("x", 9<<20)}}}, nil, ""
				}
				cursor := "loop"
				if mode == "cursor-cycle" && calls%2 == 0 {
					cursor = "other"
				}
				if mode == "page-limit" {
					cursor = fmt.Sprint(calls)
				}
				return map[string]any{"tools": []any{}, "nextCursor": cursor}, nil, ""
			})
			r := New()
			defer r.CloseAll()
			items, err := r.listMethod(context.Background(), r.newPodConn("", fake.srv.URL, ConnectionReady), RouteConfig{URL: fake.srv.URL}, "tools/list", "tools", mode != "unadvertised-second-page-error")
			if err == nil || len(items) != 0 {
				t.Fatalf("must reject incomplete list: items=%d err=%v calls=%d", len(items), err, calls)
			}
		})
	}
}

func TestCapabilityPaginationDeduplicatesAndCallsLaterTool(t *testing.T) {
	fake := newFakeMCP(t)
	fake.setRPCOverride(func(method string, _ any, params map[string]any) (any, *jsonRPCError, string) {
		if method == "tools/call" && params["name"] == "later" {
			return map[string]any{"content": []any{}}, nil, ""
		}
		if method != "tools/list" {
			return nil, nil, ""
		}
		item := map[string]any{"name": "echo", "inputSchema": map[string]any{"type": "object"}}
		if params["cursor"] == nil {
			return map[string]any{"tools": []any{item}, "nextCursor": "next"}, nil, ""
		}
		return map[string]any{"tools": []any{item, map[string]any{"name": "later", "inputSchema": map[string]any{"type": "object"}}}}, nil, ""
	})
	r := New()
	defer r.CloseAll()
	if err := r.Reload(context.Background(), "s", RouteConfig{URL: fake.srv.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if got := len(r.Get("s").Tools); got != 2 {
		t.Fatalf("tools=%d", got)
	}
	if _, err := r.RawRequest(context.Background(), "s", "", "tools/call", map[string]any{"name": "later"}, 12); err != nil {
		t.Fatal(err)
	}
}
