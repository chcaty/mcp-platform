package serviceorigin

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/mcp-platform/contracts"
)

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

func TestResolveProvenanceAllSources(t *testing.T) {
	config := contracts.McpServerConfig{DisplayName: "mcp-a", Transport: "http", URL: "http://10.0.0.2:8001/mcp"}
	finder := deploymentFinderStub{byServerID: map[string]*contracts.Deployment{
		"mcp-a": {ID: "mcp-a", State: contracts.DeploymentHealthy},
	}}
	sourceIDs := func() map[string]bool { return map[string]bool{"mcp-a": true} }

	got := Resolve(context.Background(), finder, "mcp-a", &config, sourceIDs)
	if want := []Origin{Deployment, Config, Source}; !reflect.DeepEqual(got.Owners, want) {
		t.Errorf("owners = %v, want %v", got.Owners, want)
	}
	if got.Origin != Deployment {
		t.Errorf("origin = %q, want %q", got.Origin, Deployment)
	}
	if !got.Running {
		t.Error("running = false, want true for a healthy deployment")
	}
	if got.Deployment == nil || got.Deployment.ID != "mcp-a" {
		t.Errorf("deployment = %+v, want mcp-a", got.Deployment)
	}
}

func TestResolveProvenanceUnknown(t *testing.T) {
	finder := deploymentFinderStub{byServerID: map[string]*contracts.Deployment{}}
	got := Resolve(context.Background(), finder, "missing", nil, nil)
	if got.Origin != Unknown {
		t.Errorf("origin = %q, want %q", got.Origin, Unknown)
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
	if origin := Resolve(context.Background(), failing, "missing", nil, nil).Origin; origin != Unknown {
		t.Errorf("origin after lookup failure = %q, want %q", origin, Unknown)
	}
}

func TestResolveProvenanceStartingAndStopped(t *testing.T) {
	finder := deploymentFinderStub{byServerID: map[string]*contracts.Deployment{
		"starting": {ID: "starting", State: contracts.DeploymentStarting},
		"stopped":  {ID: "stopped", State: contracts.DeploymentStopped},
	}}
	if !Resolve(context.Background(), finder, "starting", nil, nil).Running {
		t.Error("starting deployment must count as running")
	}
	if Resolve(context.Background(), finder, "stopped", nil, nil).Running {
		t.Error("stopped deployment must not count as running")
	}
}
