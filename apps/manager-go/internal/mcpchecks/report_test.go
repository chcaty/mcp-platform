package mcpchecks

import (
	"context"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/gatewaystate"
)

func TestConformanceReportsDoNotExposeCachedChecks(t *testing.T) {
	code := 0
	stored := contracts.McpConformanceReport{
		ServerID: "service",
		Status:   "passed",
		ExitCode: &code,
		Checks:   []any{map[string]string{"id": "protocol", "status": "pass"}},
	}
	runner := NewConformanceRunner()
	runner.reports["service"] = stored
	running := &runningConformance{done: make(chan struct{}), report: stored}
	close(running.done)
	runner.running["service"] = running

	latest := runner.Latest("service")
	latest.Checks[0].(map[string]string)["status"] = "fail"
	*latest.ExitCode = 1
	fromRun := runner.Run(context.Background(), gatewaystate.ServerSnapshot{ID: "service"}, nil)
	fromRun.Checks[0].(map[string]string)["status"] = "warning"
	*fromRun.ExitCode = 2

	again := runner.Latest("service")
	if again.Checks[0].(map[string]string)["status"] != "pass" || *again.ExitCode != 0 {
		t.Fatalf("cached report changed through a returned value: %+v", again)
	}
	if running.report.Checks[0].(map[string]string)["status"] != "pass" || *running.report.ExitCode != 0 {
		t.Fatalf("running report changed through a returned value: %+v", running.report)
	}
}
