package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCachingOfficialChecks(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var rpc struct {
			ID     int            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := json.NewDecoder(request.Body).Decode(&rpc); err != nil {
			t.Error(err)
			return
		}
		if request.Header.Get("Mcp-Method") != rpc.Method || request.Header.Get("Mcp-Protocol-Version") != "2026-07-28" {
			t.Errorf("headers: %v", request.Header)
		}
		result := map[string]any{"ttlMs": 1000, "cacheScope": "private"}
		if rpc.Method == "resources/list" {
			result["resources"] = []map[string]any{{"uri": "test://one"}}
		}
		if rpc.Method == "resources/read" && rpc.Params["uri"] != "test://one" {
			t.Errorf("read params: %+v", rpc.Params)
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	defer server.Close()
	checks := RunCaching(context.Background(), server.URL, "2026-07-28", server.Client())
	if len(checks) != 7 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}

func TestCachingRejectsInvalidValues(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var rpc struct {
			ID int `json:"id"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": map[string]any{"ttlMs": -1.5, "cacheScope": "global"}})
	}))
	defer server.Close()
	checks := RunCaching(context.Background(), server.URL, "2026-07-28", server.Client())
	if checks[len(checks)-2].Status != "FAILURE" || checks[len(checks)-1].Status != "FAILURE" {
		t.Fatalf("aggregate checks = %+v", checks)
	}
}
