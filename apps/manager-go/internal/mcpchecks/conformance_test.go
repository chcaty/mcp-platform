package mcpchecks

import (
	"context"
	"strings"
	"testing"

	"github.com/mcp-platform/manager/internal/gatewaystate"
)

func TestNativeCheckUnavailableWithoutGateway(t *testing.T) {
	runner := NewConformanceRunner()
	report := runner.Run(context.Background(), gatewaystate.ServerSnapshot{ID: "demo", Status: gatewaystate.ServerConnected}, nil)
	if report.Status != "unavailable" || report.Reason == "" {
		t.Fatalf("report = %#v, want unavailable with reason", report)
	}
	if !strings.Contains(report.Output, "尚未完整覆盖") {
		t.Fatalf("report output does not distinguish platform checks: %q", report.Output)
	}
	if latest := runner.Latest("demo"); latest == nil || latest.Status != "unavailable" {
		t.Fatalf("latest = %#v, want cached unavailable report", latest)
	}
}
