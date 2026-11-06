package adminapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/mcp-platform/manager/internal/authorization"
)

func TestManagementProjectionOmitsOldPublicationAndManifest(t *testing.T) {
	for _, test := range []struct {
		tool string
		body string
	}{
		{"build_mcp", `{"id":"b","mcpId":"demo","manifest":{"runtime":{"env":{"secret":"value"}}}}`},
		{"create_pipeline", `{"id":"p","mcpId":"demo","envOverrides":{"secret":{"kind":"secret","secretRef":"env:PRIVATE"}}}`},
		{"publish_tools", `{"id":"pub","activeRevision":{"revision":2,"tools":[]},"previousRevision":{"tools":[{"sourceServerId":"hidden"}]}}`},
	} {
		var input any
		if err := json.Unmarshal([]byte(test.body), &input); err != nil {
			t.Fatal(err)
		}
		projected, err := projectManagementResult(test.tool, input)
		if err != nil {
			t.Fatal(err)
		}
		output, err := json.Marshal(projected)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(output), "secret") || strings.Contains(string(output), "hidden") || strings.Contains(string(output), "manifest") {
			t.Fatalf("model projection leaked privileged configuration: %s", output)
		}
	}
}

func TestManagementResultExcludesConsoleActions(t *testing.T) {
	f := newAPIFixture(t, false)
	grant := managementTestGrant([]string{"svc-1"}, authorization.PermissionPublish)
	for _, tc := range []struct{ tool, path string }{
		{"list_builds", "/api/builds"},
		{"list_deployments", "/api/deployments"},
	} {
		response := do(t, f.api, http.MethodGet, tc.path, "")
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"actions":`) {
			t.Fatalf("expected Console %s to expose lifecycle actions", tc.path)
		}
		result, err := f.api.Execute(t.Context(), tc.tool, json.RawMessage(`{}`), grant)
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(result)
		if err != nil || !strings.Contains(string(data), `"mcpId":"svc-1"`) || strings.Contains(string(data), `"actions":`) {
			t.Errorf("%s result should expose entity state without Console actions: %s (%v)", tc.tool, data, err)
		}
	}
}

func TestManagementResultRejectsUnprojectedShapes(t *testing.T) {
	for _, tc := range []struct {
		tool string
		data any
	}{
		{"new_tool", map[string]any{"secret": "hidden"}},
		{"new_tool", []any{}},
		{"list_builds", []any{"hidden"}},
		{"list_builds", map[string]any{"items": []any{}}},
		{"read_build_log", map[string]any{"lines": []any{map[string]any{"secret": "hidden"}}}},
	} {
		if result, err := projectManagementResult(tc.tool, tc.data); err == nil || result != nil {
			t.Errorf("%s accepted an unsupported shape: %#v", tc.tool, result)
		}
	}
}

func TestManagementLogResultKeepsOnlyLogFieldsAndExactCursor(t *testing.T) {
	f := newAPIFixture(t, false)
	f.api.route = http.NewServeMux()
	f.api.route.HandleFunc("/api/builds/job-1/log", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"lines":["line"],"total":12,"hasMore":true,"reset":true,"partial":true,"continued":true,"trimPreviousCR":true,
			"cursor":{"generation":"g","byteOffset":9007199254740993,"lineOffset":7,"private":"hidden"},"headers":{"secret":"hidden"}}`)
	})
	result, err := f.api.Execute(t.Context(), "read_build_log", json.RawMessage(`{"buildId":"job-1"}`), managementTestGrant([]string{"svc-1"}, authorization.PermissionDeploy))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"lines":["line"]`, `"total":12`, `"generation":"g"`, `"byteOffset":9007199254740993`, `"lineOffset":7`,
		`"hasMore":true`, `"reset":true`, `"partial":true`, `"continued":true`, `"trimPreviousCR":true`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %s in %s", want, data)
		}
	}
	if strings.Contains(string(data), "hidden") {
		t.Errorf("unexpected internal log fields in %s", data)
	}
}
