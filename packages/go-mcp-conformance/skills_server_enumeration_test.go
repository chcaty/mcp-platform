package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSkillsEnumerationEmptyCatalog(t *testing.T) {
	getCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		defer request.Body.Close()
		var rpc struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		result := map[string]any{"resultType": "complete", "ttlMs": 0, "cacheScope": "private"}
		switch rpc.Method {
		case "server/discover":
			result["capabilities"] = map[string]any{"resources": map[string]any{}, "extensions": map[string]any{skillsExtensionID: map[string]any{}}}
		case "skills/list":
			result["skills"] = []any{}
		case "skills/get":
			getCalled = true
		}
		writeJSON(writer, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	defer server.Close()
	checks := RunSkillsEnumeration(context.Background(), server.URL, nil)
	if getCalled {
		t.Fatal("skills/get was called for an empty permitted catalog")
	}
	if len(checks) != len(skillsEnumerationIDs) {
		t.Fatalf("checks = %d, want %d", len(checks), len(skillsEnumerationIDs))
	}
	statuses := map[string]string{}
	for _, check := range checks {
		statuses[check.ID] = check.Status
	}
	if statuses["sep-2640-capability-commits-to-methods"] != "SUCCESS" || statuses["sep-2640-skills-get-unknown-uri-invalid-params"] != "SKIPPED" || statuses["sep-2640-entry-uri-required"] != "SKIPPED" {
		t.Fatalf("empty catalog statuses = %v", statuses)
	}
}
