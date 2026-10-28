package control

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/gatewaycontrol"
	"github.com/mcp-platform/manager/internal/gatewaystate"
)

// deploymentRegistryStub is an in-memory RegistryLike.
type deploymentRegistryStub struct {
	entries []gatewaystate.ServerSnapshot
	removed []string
	// failOn lists ids whose removal fails.
	failOn map[string]bool
}

func (s *deploymentRegistryStub) Reload(_ context.Context, id string, config contracts.McpServerConfig) (*gatewaystate.ServerSnapshot, error) {
	for index := range s.entries {
		if s.entries[index].ID == id {
			s.entries[index].Config = config
			snapshot := s.entries[index]
			return &snapshot, nil
		}
	}
	s.entries = append(s.entries, gatewaystate.ServerSnapshot{ID: id, Config: config})
	snapshot := s.entries[len(s.entries)-1]
	return &snapshot, nil
}

func (s *deploymentRegistryStub) Remove(_ context.Context, id string) error {
	if s.failOn[id] {
		return errors.New("remove failed")
	}
	s.removed = append(s.removed, id)
	kept := make([]gatewaystate.ServerSnapshot, 0, len(s.entries))
	for _, entry := range s.entries {
		if entry.ID != id {
			kept = append(kept, entry)
		}
	}
	s.entries = kept
	return nil
}

func (s *deploymentRegistryStub) List() []gatewaystate.ServerSnapshot {
	return append([]gatewaystate.ServerSnapshot(nil), s.entries...)
}

func TestDeploymentServerConfigsSingleEndpoint(t *testing.T) {
	deployment := &contracts.Deployment{
		ID:          "mcp-a",
		McpID:       "mcp-a",
		InternalURL: "http://10.0.0.2:8001/mcp",
		State:       contracts.DeploymentHealthy,
	}
	configs := DeploymentServerConfigs(deployment)
	if len(configs) != 1 {
		t.Fatalf("expected 1 registration, got %d", len(configs))
	}
	if configs[0].ID != "mcp-a" {
		t.Errorf("id = %q, want %q", configs[0].ID, "mcp-a")
	}
	if configs[0].Config.URL != "http://10.0.0.2:8001/mcp" {
		t.Errorf("url = %q, want %q", configs[0].Config.URL, "http://10.0.0.2:8001/mcp")
	}
	if configs[0].Config.DisplayName != "mcp-a" {
		t.Errorf("displayName = %q, want %q", configs[0].Config.DisplayName, "mcp-a")
	}
	if configs[0].Config.Transport != "http" || !configs[0].Config.Enabled || !configs[0].Config.Expose {
		t.Errorf("unexpected registration: %+v", configs[0].Config)
	}
	if ids := gatewaycontrol.DeploymentServerIDs(deployment); !reflect.DeepEqual(ids, []string{"mcp-a"}) {
		t.Errorf("server ids = %v, want [mcp-a]", ids)
	}
}

func TestDeploymentServerConfigsMultiEndpoint(t *testing.T) {
	deployment := &contracts.Deployment{
		ID:          "mcp-a",
		McpID:       "mcp-a",
		InternalURL: "http://10.0.0.2:8001",
		State:       contracts.DeploymentHealthy,
		Endpoints: []contracts.McpEndpoint{
			{ID: "mcp-a-one", DisplayName: "One", Path: "/mcp1"},
			{ID: "mcp-a-two", DisplayName: "Two", Path: "mcp2"},
		},
	}
	configs := DeploymentServerConfigs(deployment)
	if len(configs) != 2 {
		t.Fatalf("expected 2 registrations, got %d", len(configs))
	}
	if configs[0].ID != "mcp-a-one" || configs[1].ID != "mcp-a-two" {
		t.Errorf("ids = [%q %q], want [mcp-a-one mcp-a-two]", configs[0].ID, configs[1].ID)
	}
	if configs[0].Config.URL != "http://10.0.0.2:8001/mcp1" {
		t.Errorf("url[0] = %q, want %q", configs[0].Config.URL, "http://10.0.0.2:8001/mcp1")
	}
	if configs[1].Config.URL != "http://10.0.0.2:8001/mcp2" {
		t.Errorf("url[1] = %q, want %q", configs[1].Config.URL, "http://10.0.0.2:8001/mcp2")
	}
	if configs[0].Config.DisplayName != "One" || configs[1].Config.DisplayName != "Two" {
		t.Errorf("display names = [%q %q], want [One Two]", configs[0].Config.DisplayName, configs[1].Config.DisplayName)
	}
	ids := gatewaycontrol.DeploymentServerIDs(deployment)
	if !reflect.DeepEqual(ids, []string{"mcp-a-one", "mcp-a-two"}) {
		t.Errorf("server ids = %v, want [mcp-a-one mcp-a-two]", ids)
	}
}

func TestSweepDeploymentStaleEndpoints(t *testing.T) {
	registry := &deploymentRegistryStub{entries: []gatewaystate.ServerSnapshot{
		{ID: "mcp-a-old", Config: contracts.McpServerConfig{Transport: "http", URL: "http://10.0.0.2:8001/mcp-old"}},
		{ID: "mcp-a", Config: contracts.McpServerConfig{Transport: "http", URL: "http://10.0.0.2:8001/mcp"}},
		{ID: "mcp-b", Config: contracts.McpServerConfig{Transport: "http", URL: "http://10.0.0.9:8001/mcp"}},
	}}
	deployment := &contracts.Deployment{ID: "mcp-a", InternalURL: "http://10.0.0.2:8001"}

	SweepDeploymentStaleEndpoints(context.Background(), registry, deployment, map[string]bool{"mcp-a": true})

	if want := []string{"mcp-a-old"}; !reflect.DeepEqual(registry.removed, want) {
		t.Errorf("removed = %v, want %v", registry.removed, want)
	}
	remaining := map[string]bool{}
	for _, entry := range registry.List() {
		remaining[entry.ID] = true
	}
	if remaining["mcp-a-old"] {
		t.Error("stale registration still registered")
	}
	if !remaining["mcp-a"] {
		t.Error("current registration was removed")
	}
	if !remaining["mcp-b"] {
		t.Error("registration of another container was removed")
	}
}

func TestSweepDeploymentStaleEndpointsIgnoresRemovalFailure(t *testing.T) {
	registry := &deploymentRegistryStub{
		entries: []gatewaystate.ServerSnapshot{
			{ID: "mcp-a-old", Config: contracts.McpServerConfig{Transport: "http", URL: "http://10.0.0.2:8001/mcp-old"}},
		},
		failOn: map[string]bool{"mcp-a-old": true},
	}
	deployment := &contracts.Deployment{ID: "mcp-a", InternalURL: "http://10.0.0.2:8001"}

	SweepDeploymentStaleEndpoints(context.Background(), registry, deployment, map[string]bool{"mcp-a": true})

	if len(registry.removed) != 0 {
		t.Errorf("removed = %v, want none", registry.removed)
	}
	if len(registry.List()) != 1 {
		t.Error("a failed removal must not drop the entry")
	}
}

func TestSweepDeploymentStaleEndpointsWithoutInternalURL(t *testing.T) {
	registry := &deploymentRegistryStub{entries: []gatewaystate.ServerSnapshot{
		{ID: "mcp-a", Config: contracts.McpServerConfig{Transport: "http", URL: "http://10.0.0.2:8001/mcp"}},
	}}
	SweepDeploymentStaleEndpoints(context.Background(), registry, &contracts.Deployment{ID: "mcp-a"}, nil)
	if len(registry.removed) != 0 {
		t.Errorf("removed = %v, want none", registry.removed)
	}
}
