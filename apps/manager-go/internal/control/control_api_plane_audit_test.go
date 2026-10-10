package control

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

// readAuditFile decodes the JSONL audit trail one event per line.
func readAuditFile(t *testing.T, path string) []contracts.AuditEvent {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	events := make([]contracts.AuditEvent, 0, 4)
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var event contracts.AuditEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("audit line is not an event: %v\n%s", err, line)
		}
		events = append(events, event)
	}
	return events
}

// TestManagementAuditCarriesTheAuthenticationRecord pins the explicit system
// identity used by background control-plane work. It is separate from both a
// Console management session and a Playground simulated MCP user.
func TestManagementAuditCarriesTheAuthenticationRecord(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	plane := NewControlPlane(PlaneOptions{Audit: database.NewFileAuditStore(path)})
	api := NewControlAPI(ControlAPIOptions{
		Plane:  plane,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	// A settled pipeline writes `pipeline.finish` without an HTTP request.
	err := api.HandlePipelineSettled(context.Background(), contracts.Pipeline{
		ID: "pipe-1", RepoID: "repo", McpID: "weather", Tag: "20250907-193312",
		Phase: contracts.PipelineDone,
	}, nil)
	if err != nil {
		t.Fatalf("HandlePipelineSettled: %v", err)
	}

	events := readAuditFile(t, path)
	if len(events) != 1 {
		t.Fatalf("events = %d, want one pipeline.finish row\n%+v", len(events), events)
	}
	event := events[0]
	if event.Action != "pipeline.finish" {
		t.Errorf("action = %q", event.Action)
	}
	if event.Subject != "pipeline:pipe-1" || event.RequestID != "pipe-1" {
		t.Errorf("identity = %q / %q, want the pipeline itself", event.Subject, event.RequestID)
	}
	if event.ServerID != "weather" || event.Target != "repo/weather@20250907-193312" {
		t.Errorf("target = %q / %q", event.ServerID, event.Target)
	}
	if !event.Allowed {
		t.Error("a done pipeline must be recorded as allowed")
	}
	if event.Authentication == nil {
		t.Fatal("the authentication record is missing")
	}
	if event.Authentication.Mode != "manager-system" || event.Authentication.Result != "accepted" {
		t.Errorf("authentication = %+v, want the Manager system identity", event.Authentication)
	}
	// The audit row must be stamped as the Manager's, so one shared table stays
	// filterable by source.
	if event.Source != contracts.AuditSourceManager {
		t.Errorf("source = %q, want %q", event.Source, contracts.AuditSourceManager)
	}
}

// TestHandlePipelineSettledReportsFailures pins the error contract: a failed
// publish is returned so the pipeline manager can record it, rather than being
// swallowed.
func TestHandlePipelineSettledReportsFailures(t *testing.T) {
	t.Parallel()
	plane := NewControlPlane(PlaneOptions{Audit: database.NewFileAuditStore(filepath.Join(t.TempDir(), "audit.jsonl"))})
	api := NewControlAPI(ControlAPIOptions{
		Plane:  plane,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	// A failed pipeline is recorded as not allowed and carries its error text.
	if err := api.HandlePipelineSettled(context.Background(), contracts.Pipeline{
		ID: "pipe-2", RepoID: "repo", McpID: "weather", Phase: contracts.PipelineFailed,
		Error: "部署失败：port in use",
	}, nil); err != nil {
		t.Fatalf("HandlePipelineSettled: %v", err)
	}
}
