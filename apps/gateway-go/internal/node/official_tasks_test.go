package node

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/gateway/internal/config"
)

// These are the unmodified server scenarios from conformance 0.2.0-alpha.12,
// upstream commit c37eec888e1c6ff140af79987a40008548b7cc5f. Its notifications
// scenario currently reports SKIPPED pending an upstream observation harness.
func TestOfficialMCPTasksConformance(t *testing.T) {
	runner := os.Getenv("GATEWAY_TEST_MCP_CONFORMANCE")
	if runner == "" {
		t.Skip("run npm run test:mcp:tasks for official Tasks integration checks")
	}
	if _, err := os.Stat(runner); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal(err)
	}
	output := os.Getenv("GATEWAY_TEST_MCP_CONFORMANCE_OUTPUT")
	if output == "" {
		output = t.TempDir()
	}
	output = filepath.Join(output, "tasks")
	if err := os.MkdirAll(output, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{
		"tasks-capability-negotiation", "tasks-dispatch-and-envelope", "tasks-lifecycle",
		"tasks-mrtr-composition", "tasks-mrtr-input", "tasks-request-headers",
		"tasks-request-state-removal", "tasks-required-task-error", "tasks-status-notifications", "tasks-wire-fields",
	} {
		t.Run(scenario, func(t *testing.T) {
			reportDir, err := os.MkdirTemp(output, scenario+"-")
			if err != nil {
				t.Fatal(err)
			}
			n := newTestNode(t, func(c *config.Config) { c.AuthMode = "none" })
			registerServer(t, n, "srv-1", newOfficialTaskDownstream(t), true)
			server := newOfficialTaskGateway(t, n, reportDir)
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			args := []string{runner, "server", "--url", server.URL + "/mcp/srv-1",
				"--scenario", scenario, "--spec-version", "2026-07-28", "--force", "--timeout", "45000",
				"--output-dir", reportDir, "--verbose"}
			if scenario == "tasks-dispatch-and-envelope" {
				args = append(args, "--expected-failures", filepath.Join("testdata", "official_tasks_expected_failures.yaml"))
			}
			cmd := exec.CommandContext(ctx, "node", args...)
			result, err := cmd.CombinedOutput()
			if writeErr := os.WriteFile(filepath.Join(reportDir, "runner.log"), result, 0o600); writeErr != nil {
				t.Fatal(writeErr)
			}
			if err != nil {
				t.Fatalf("official Tasks scenario: %v\n%s", err, result)
			}
			verifyOfficialTaskChecks(t, scenario, reportDir)
		})
	}
}

func verifyOfficialTaskChecks(t *testing.T, scenario, reportDir string) {
	t.Helper()
	var checks []struct {
		ID           string `json:"id"`
		Status       string `json:"status"`
		ErrorMessage string `json:"errorMessage"`
	}
	if err := filepath.WalkDir(reportDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || entry.Name() != "checks.json" {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return json.Unmarshal(data, &checks)
	}); err != nil {
		t.Fatal(err)
	}
	if len(checks) == 0 {
		t.Fatal("official runner produced no checks; applicability skips do not count as coverage")
	}
	expectedFailure := false
	notificationSkip := ""
	for _, check := range checks {
		if scenario == "tasks-dispatch-and-envelope" && check.ID == "tasks-result-type-complete-on-non-task-responses" {
			if check.Status != "FAILURE" || !strings.Contains(check.ErrorMessage, "UpdateTaskRequestV2Schema") ||
				!strings.Contains(check.ErrorMessage, "/$defs/InputResponse/anyOf") || !strings.Contains(check.ErrorMessage, `missing properties: ["action"]`) {
				t.Errorf("upstream baseline changed: %s %s", check.Status, check.ErrorMessage)
			} else {
				expectedFailure = true
				t.Logf("upstream XFAIL %s: %s", check.ID, check.ErrorMessage)
			}
			continue
		}
		if check.Status == "FAILURE" {
			t.Errorf("%s: %s", check.ID, check.ErrorMessage)
		}
		if check.Status == "SKIPPED" {
			if scenario != "tasks-status-notifications" || check.ID != "tasks-status-notifications" {
				t.Errorf("unexpected skipped official check %s: %s", check.ID, check.ErrorMessage)
			} else {
				notificationSkip = check.ErrorMessage
				t.Logf("upstream SKIPPED %s: %s", check.ID, check.ErrorMessage)
			}
		}
	}
	if scenario == "tasks-dispatch-and-envelope" {
		if !expectedFailure {
			t.Error("expected upstream check is absent, skipped, or no longer has its known schema conflict")
		} else if !t.Failed() {
			t.Skipf("upstream XFAIL %s; other official checks passed", "tasks-result-type-complete-on-non-task-responses")
		}
	}
	if scenario == "tasks-status-notifications" && !t.Failed() {
		if notificationSkip == "" {
			t.Fatal("upstream notification scenario no longer reports its known harness skip")
		}
		t.Skipf("official upstream SKIPPED: %s", notificationSkip)
	}
}
