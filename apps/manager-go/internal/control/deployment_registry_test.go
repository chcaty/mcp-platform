package control

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

// deploymentRegistryStub is an in-memory RegistryLike.
type deploymentRegistryStub struct {
	entries []ServerSnapshot
	removed []string
	// failOn lists ids whose removal fails.
	failOn map[string]bool
}

func (s *deploymentRegistryStub) Reload(_ context.Context, id string, config contracts.McpServerConfig) (*ServerSnapshot, error) {
	for index := range s.entries {
		if s.entries[index].ID == id {
			s.entries[index].Config = config
			snapshot := s.entries[index]
			return &snapshot, nil
		}
	}
	s.entries = append(s.entries, ServerSnapshot{ID: id, Config: config})
	snapshot := s.entries[len(s.entries)-1]
	return &snapshot, nil
}

func (s *deploymentRegistryStub) Remove(_ context.Context, id string) error {
	if s.failOn[id] {
		return errors.New("remove failed")
	}
	s.removed = append(s.removed, id)
	kept := make([]ServerSnapshot, 0, len(s.entries))
	for _, entry := range s.entries {
		if entry.ID != id {
			kept = append(kept, entry)
		}
	}
	s.entries = kept
	return nil
}

func (s *deploymentRegistryStub) List() []ServerSnapshot {
	return append([]ServerSnapshot(nil), s.entries...)
}

// deploymentFinderStub is an in-memory DeploymentFinder.
type deploymentFinderStub struct {
	byServerID map[string]*contracts.Deployment
	err        error
}

func (s deploymentFinderStub) FindByServerID(_ context.Context, serverID string) (*contracts.Deployment, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.byServerID[serverID], nil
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
	if ids := DeploymentServerIDs(deployment); !reflect.DeepEqual(ids, []string{"mcp-a"}) {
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
	ids := DeploymentServerIDs(deployment)
	if !reflect.DeepEqual(ids, []string{"mcp-a-one", "mcp-a-two"}) {
		t.Errorf("server ids = %v, want [mcp-a-one mcp-a-two]", ids)
	}
}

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

func TestResolveServerProvenanceAllSources(t *testing.T) {
	config := contracts.McpServerConfig{DisplayName: "mcp-a", Transport: "http", URL: "http://10.0.0.2:8001/mcp"}
	finder := deploymentFinderStub{byServerID: map[string]*contracts.Deployment{
		"mcp-a": {ID: "mcp-a", State: contracts.DeploymentHealthy},
	}}
	sourceIDs := func() map[string]bool { return map[string]bool{"mcp-a": true} }

	got := ResolveServerProvenance(context.Background(), finder, "mcp-a", &config, sourceIDs)
	if want := []ServerOrigin{OriginDeployment, OriginConfig, OriginSource}; !reflect.DeepEqual(got.Owners, want) {
		t.Errorf("owners = %v, want %v", got.Owners, want)
	}
	if got.Origin != OriginDeployment {
		t.Errorf("origin = %q, want %q", got.Origin, OriginDeployment)
	}
	if !got.Running {
		t.Error("running = false, want true for a healthy deployment")
	}
	if got.Deployment == nil || got.Deployment.ID != "mcp-a" {
		t.Errorf("deployment = %+v, want mcp-a", got.Deployment)
	}
}

func TestResolveServerProvenanceUnknown(t *testing.T) {
	finder := deploymentFinderStub{byServerID: map[string]*contracts.Deployment{}}
	got := ResolveServerProvenance(context.Background(), finder, "missing", nil, nil)
	if got.Origin != OriginUnknown {
		t.Errorf("origin = %q, want %q", got.Origin, OriginUnknown)
	}
	if len(got.Owners) != 0 {
		t.Errorf("owners = %v, want none", got.Owners)
	}
	if got.Running {
		t.Error("running = true, want false")
	}
	if got.Deployment != nil {
		t.Errorf("deployment = %+v, want nil", got.Deployment)
	}

	// A lookup failure is not an owner either.
	failing := deploymentFinderStub{err: errors.New("store unavailable")}
	if origin := ResolveServerProvenance(context.Background(), failing, "missing", nil, nil).Origin; origin != OriginUnknown {
		t.Errorf("origin after lookup failure = %q, want %q", origin, OriginUnknown)
	}
}

func TestResolveServerProvenanceStartingAndStopped(t *testing.T) {
	finder := deploymentFinderStub{byServerID: map[string]*contracts.Deployment{
		"starting": {ID: "starting", State: contracts.DeploymentStarting},
		"stopped":  {ID: "stopped", State: contracts.DeploymentStopped},
	}}
	if !ResolveServerProvenance(context.Background(), finder, "starting", nil, nil).Running {
		t.Error("starting deployment must count as running")
	}
	if ResolveServerProvenance(context.Background(), finder, "stopped", nil, nil).Running {
		t.Error("stopped deployment must not count as running")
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

func TestSweepDeploymentStaleEndpoints(t *testing.T) {
	registry := &deploymentRegistryStub{entries: []ServerSnapshot{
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
		entries: []ServerSnapshot{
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
	registry := &deploymentRegistryStub{entries: []ServerSnapshot{
		{ID: "mcp-a", Config: contracts.McpServerConfig{Transport: "http", URL: "http://10.0.0.2:8001/mcp"}},
	}}
	SweepDeploymentStaleEndpoints(context.Background(), registry, &contracts.Deployment{ID: "mcp-a"}, nil)
	if len(registry.removed) != 0 {
		t.Errorf("removed = %v, want none", registry.removed)
	}
}
