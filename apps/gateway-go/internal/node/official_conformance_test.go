package node

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/mcp-platform/gateway/internal/config"
)

// The official runner is a development dependency. Ordinary Go builds and
// tests need no Node runtime; CI explicitly enables this isolated integration.
func TestOfficialMCPConformance(t *testing.T) {
	runner := os.Getenv("GATEWAY_TEST_MCP_CONFORMANCE")
	if runner == "" {
		t.Skip("run npm run test:mcp for official protocol integration checks")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal(err)
	}
	n := newTestNode(t, func(c *config.Config) { c.AuthMode = "none" })
	downstream := newFakeDownstream(t)
	installOfficialDiagnostics(t, downstream)
	registerServer(t, n, "srv-1", downstream, true)
	server := httptest.NewServer(n.handler())
	t.Cleanup(server.Close)
	output := os.Getenv("GATEWAY_TEST_MCP_CONFORMANCE_OUTPUT")
	if output == "" {
		output = t.TempDir()
	}
	for _, version := range []string{"2025-11-25", "2026-07-28"} {
		scenarios := []string{"tools-list", "resources-list", "prompts-list"}
		if version == "2026-07-28" {
			scenarios = append(scenarios, "server-stateless", "sep-2164-resource-not-found")
		} else {
			scenarios = append(scenarios, "server-initialize")
		}
		for _, scenario := range scenarios {
			t.Run(version+"/"+scenario, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, "node", runner, "server", "--url", server.URL+"/mcp/srv-1",
					"--scenario", scenario, "--spec-version", version, "--timeout", "10000",
					"--output-dir", filepath.Join(output, version, scenario), "--verbose")
				result, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("official %s %s: %v\n%s", version, scenario, err, result)
				}
			})
		}
	}
}

// Only the official runner's diagnostic tool names live in this fixture, never
// in a production server. The streaming/logging probes may complete as JSON;
// they must not emit independent requests or unrequested log notifications.
func installOfficialDiagnostics(t *testing.T, downstream *fakeDownstream) {
	t.Helper()
	for _, name := range []string{"test_missing_capability", "test_streaming_elicitation", "test_logging_tool"} {
		downstream.tools = append(downstream.tools, map[string]any{
			"name": name, "description": "Official protocol diagnostic", "inputSchema": map[string]any{"type": "object"},
		})
	}
	downstream.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		var rpc struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal(body, &rpc) == nil && rpc.Method == "tools/call" && rpc.Params["name"] == "test_missing_capability" {
			meta, _ := rpc.Params["_meta"].(map[string]any)
			capabilities, _ := meta["io.modelcontextprotocol/clientCapabilities"].(map[string]any)
			if _, declared := capabilities["sampling"]; !declared {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "error": map[string]any{
					"code": -32021, "message": "Missing sampling capability", "data": map[string]any{"requiredCapabilities": map[string]any{"sampling": map[string]any{}}},
				}})
				return
			}
		}
		downstream.handle(w, r)
	}))
	t.Cleanup(downstream.srv.Close)
}
