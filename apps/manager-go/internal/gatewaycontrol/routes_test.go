package gatewaycontrol

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestDeploymentRoutesMultiEndpoint(t *testing.T) {
	deployments := []contracts.Deployment{
		{
			ID:          "mcp-a",
			InternalURL: "http://10.0.0.2:8001",
			State:       contracts.DeploymentHealthy,
			Image:       "registry/mcp-a:1",
			Endpoints: []contracts.McpEndpoint{
				{ID: "mcp-a-one", DisplayName: "One", Path: "/mcp1"},
				{ID: "mcp-a-two", DisplayName: "Two", Path: "/mcp2"},
			},
		},
		{ID: "mcp-down", InternalURL: "http://10.0.0.3:8001/mcp", State: contracts.DeploymentError},
	}
	servers := DeploymentRoutes(deployments, nil)
	if len(servers) != 2 {
		t.Fatalf("expected 2 route entries, got %d", len(servers))
	}
	one, ok := servers["mcp-a-one"]
	if !ok {
		t.Fatalf("missing route entry mcp-a-one: %v", servers)
	}
	if one.URL != "http://10.0.0.2:8001/mcp1" {
		t.Errorf("url = %q, want %q", one.URL, "http://10.0.0.2:8001/mcp1")
	}
	if one.CapabilityRevision != "registry/mcp-a:1" {
		t.Errorf("capabilityRevision = %q, want %q", one.CapabilityRevision, "registry/mcp-a:1")
	}
	if one.Autoscaling != nil {
		t.Errorf("autoscaling = %+v, want nil", one.Autoscaling)
	}
	if _, ok := servers["mcp-down"]; ok {
		t.Error("unhealthy deployment must not be routable")
	}
}

func TestDeploymentRoutesAutoscalingDefaults(t *testing.T) {
	deployments := []contracts.Deployment{{
		ID:          "mcp-a",
		InternalURL: "http://10.0.0.2:8001/mcp",
		State:       contracts.DeploymentHealthy,
		Runtime:     &contracts.McpRuntimeSpec{Port: 8001, McpPath: "/mcp"},
	}}
	servers := DeploymentRoutes(deployments, &contracts.McpAutoscalingSpec{Enabled: true, TargetActiveTasksPerReplica: 7})
	entry, ok := servers["mcp-a"]
	if !ok {
		t.Fatalf("missing route entry mcp-a: %v", servers)
	}
	if entry.Autoscaling == nil || entry.Autoscaling.TargetActiveTasksPerReplica == nil {
		t.Fatalf("autoscaling = %+v, want a target", entry.Autoscaling)
	}
	if got := *entry.Autoscaling.TargetActiveTasksPerReplica; got != 7 {
		t.Errorf("target = %v, want 7", got)
	}
}

func TestCreateRoutesDocument(t *testing.T) {
	servers := map[string]contracts.RouteServerEntry{
		"mcp-a": {DisplayName: "A", URL: "http://10.0.0.2:8001/mcp", Transport: "http", Expose: true},
	}
	grants := []contracts.AccessGrant{{SubjectType: "authenticated", SubjectID: "*", ServerID: "mcp-a", Actions: []string{"call"}}}
	mapping := contracts.ClaimMapping{Username: "preferred_username"}

	document := CreateRoutesDocument(grants, mapping, servers, nil)
	if document.Version != 1 {
		t.Errorf("version = %d, want 1", document.Version)
	}
	if document.GeneratedAt == "" {
		t.Fatal("generatedAt is empty")
	}
	if _, err := time.Parse(time.RFC3339, document.GeneratedAt); err != nil {
		t.Errorf("generatedAt %q is not RFC3339: %v", document.GeneratedAt, err)
	}
	if len(document.Grants) != 1 || document.ClaimMapping.Username != "preferred_username" {
		t.Errorf("grants/claimMapping not carried: %+v", document)
	}
	if len(document.Servers) != 1 {
		t.Errorf("servers = %v, want one entry", document.Servers)
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// The TypeScript createRoutesDocument() always emits `publications`, even
	// empty, and the routes checksum covers the emitted JSON — so an empty map
	// must round-trip as `{}`, not be omitted.
	if !strings.Contains(string(encoded), `"publications":{}`) {
		t.Errorf("empty publications must be emitted as {}, got %s", encoded)
	}

	published := map[string]contracts.RouteToolPublication{
		"tools-a": {DisplayName: "Tools A", Revision: 1, Tools: []contracts.ToolPublicationBinding{}},
	}
	withPublications := CreateRoutesDocument(grants, mapping, servers, published)
	if len(withPublications.Publications) != 1 {
		t.Errorf("publications = %v, want one entry", withPublications.Publications)
	}
}
