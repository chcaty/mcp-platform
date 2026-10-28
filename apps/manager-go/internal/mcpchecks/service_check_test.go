package mcpchecks

import (
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/gatewaystate"
	"github.com/mcp-platform/manager/internal/mcpclient"
	"github.com/mcp-platform/mcptasks"
)

func TestServiceCheckDoesNotFailUnlistedAppResource(t *testing.T) {
	report := ServiceCheckReport(gatewaystate.ServerSnapshot{
		ID: "weather", Status: gatewaystate.ServerConnected,
		Tools: []mcpclient.Tool{{Name: "weather", InputSchema: map[string]any{"type": "object"},
			Meta: map[string]any{"ui": map[string]any{"resourceUri": "ui://weather/dashboard"}}}},
	}, nil)
	for _, check := range report.Checks {
		if check.ID == "mcp-apps" {
			if check.Status != contracts.CheckPass {
				t.Fatalf("unlisted UI resource status = %q, want pass", check.Status)
			}
			return
		}
	}
	t.Fatal("MCP Apps check is missing")
}

func TestServiceCheckReportsMalformedTasksDeclaration(t *testing.T) {
	report := ServiceCheckReport(gatewaystate.ServerSnapshot{
		ID: "tasks", Status: gatewaystate.ServerConnected,
		Protocol: &contracts.McpProtocolDiagnostics{
			NegotiatedVersion: mcptasks.SpecVersion, Era: "modern",
			Capabilities: map[string]any{"extensions": map[string]any{mcptasks.ExtensionID: nil}},
		},
	}, nil)
	for _, check := range report.Checks {
		if check.ID == "mcp-tasks" {
			if check.Status != contracts.CheckFail {
				t.Fatalf("Tasks declaration check = %+v", check)
			}
			return
		}
	}
	t.Fatal("Tasks declaration check is missing")
}
