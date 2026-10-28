package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/gatewayregistry"
	"github.com/mcp-platform/manager/internal/gatewaystate"
	"github.com/mcp-platform/manager/internal/testfixture"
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
	plane := New(Options{Audit: database.NewFileAuditStore(path)})

	// A settled pipeline writes `pipeline.finish` without an HTTP request.
	err := plane.HandlePipelineSettled(context.Background(), contracts.Pipeline{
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

// A failed pipeline still records its terminal status and error under the
// system identity, even when no deployment was produced.
func TestPipelineSettlementAuditsFailedPhase(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	plane := New(Options{Audit: database.NewFileAuditStore(path)})

	// A failed pipeline is recorded as not allowed and carries its error text.
	if err := plane.HandlePipelineSettled(context.Background(), contracts.Pipeline{
		ID: "pipe-2", RepoID: "repo", McpID: "weather", Phase: contracts.PipelineFailed,
		Error: "部署失败：port in use",
	}, nil); err != nil {
		t.Fatalf("HandlePipelineSettled: %v", err)
	}
	events := readAuditFile(t, path)
	if len(events) != 1 || events[0].Allowed || events[0].Error != "部署失败：port in use" {
		t.Fatalf("failed pipeline audit = %+v", events)
	}
}

func TestPipelineSettlementReturnsAuditFailure(t *testing.T) {
	plane := New(Options{Audit: database.NewFileAuditStore("")})
	err := plane.HandlePipelineSettled(context.Background(), testfixture.Pipeline(), nil)
	if err == nil || !strings.Contains(err.Error(), "audit pipeline.finish") {
		t.Fatalf("HandlePipelineSettled error = %v, want audit failure", err)
	}
}

func TestPipelineSettlementRegistersHealthyDeployment(t *testing.T) {
	gateway := testfixture.NewGateway(t)
	registry := gatewayregistry.NewRegistry(gatewayregistry.RegistryOptions{GatewayBaseURL: gateway.URL})
	t.Cleanup(func() { _ = registry.CloseAll(context.Background()) })
	plane := New(Options{Registry: registry})
	deployment := testfixture.Deployment()

	if err := plane.HandlePipelineSettled(context.Background(), testfixture.Pipeline(), &deployment); err != nil {
		t.Fatalf("HandlePipelineSettled: %v", err)
	}
	snapshot, ok := registry.Get(deployment.ID)
	if !ok {
		t.Fatalf("pipeline settlement did not register %q", deployment.ID)
	}
	if snapshot.Status != gatewaystate.ServerConnected {
		t.Fatalf("registered server status = %q, want connected: %s", snapshot.Status, snapshot.Error)
	}
}

func TestPipelineSettlementKeepsUnreachableDeploymentVisible(t *testing.T) {
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "route unavailable", http.StatusServiceUnavailable)
	}))
	defer gateway.Close()
	registry := gatewayregistry.NewRegistry(gatewayregistry.RegistryOptions{GatewayBaseURL: gateway.URL})
	defer func() { _ = registry.CloseAll(context.Background()) }()
	plane := New(Options{Registry: registry})
	deployment := testfixture.Deployment()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := plane.HandlePipelineSettled(ctx, testfixture.Pipeline(), &deployment); err != nil {
		t.Fatalf("HandlePipelineSettled: %v", err)
	}
	snapshot, ok := registry.Get(deployment.ID)
	if !ok {
		t.Fatalf("unreachable deployment %q disappeared from the registry", deployment.ID)
	}
	if snapshot.Status != gatewaystate.ServerError || snapshot.Error == "" {
		t.Fatalf("registered server = %+v, want a visible error snapshot", snapshot)
	}
}
