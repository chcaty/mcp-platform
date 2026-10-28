package checks

import (
	"testing"

	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
	"github.com/mcp-platform/mcptasks"
)

func TestNativeToolChecksRejectInvalidDeclarations(t *testing.T) {
	var failures []string
	checkNativeTools([]mcpclient.Tool{
		{Name: "search", InputSchema: map[string]any{"type": "object"}},
		{Name: "search", InputSchema: map[string]any{"type": "array"}, OutputSchema: map[string]any{"type": "string"}},
	}, func(id, status, _ string) {
		if status == "fail" {
			failures = append(failures, id)
		}
	})
	for _, id := range []string{"tool-name", "tool-schema", "tool-output-schema"} {
		found := false
		for _, failure := range failures {
			if failure == id {
				found = true
			}
		}
		if !found {
			t.Errorf("missing %s failure in %v", id, failures)
		}
	}
}

func TestNativeTasksDeclarationChecksVersionAndShape(t *testing.T) {
	valid := map[string]any{"extensions": map[string]any{mcptasks.ExtensionID: map[string]any{}}}
	for _, tc := range []struct {
		name, version, wantStatus string
		capabilities              map[string]any
	}{
		{"current", mcptasks.SpecVersion, "pass", valid},
		{"legacy", "2025-03-26", "fail", valid},
		{"malformed", mcptasks.SpecVersion, "fail", map[string]any{"extensions": map[string]any{mcptasks.ExtensionID: nil}}},
		{"absent", mcptasks.SpecVersion, "pass", map[string]any{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var statuses []string
			checkNativeTasks(tc.version, tc.capabilities, func(_, status, _ string) {
				statuses = append(statuses, status)
			})
			if len(statuses) == 0 || statuses[0] != tc.wantStatus {
				t.Fatalf("Tasks checks = %v, want %s", statuses, tc.wantStatus)
			}
		})
	}
}
