package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestDeploymentManagerRollbackAndRetry(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{deployResult: DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)

	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy(v1) error = %v", err)
	}
	driver.deployResult = DeployResult{ContainerID: "container-2", InternalURL: "http://10.0.0.2:8000/mcp"}
	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v2"}); err != nil {
		t.Fatalf("Deploy(v2) error = %v", err)
	}
	stored, err := manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if stored.PreviousImage != "registry.local/weather:v1" {
		t.Fatalf("previousImage = %q", stored.PreviousImage)
	}

	rolled, err := manager.Rollback(ctx, "weather")
	if err != nil {
		t.Fatalf("Rollback() error = %v", err)
	}
	if rolled == nil || rolled.Image != "registry.local/weather:v1" || rolled.State != contracts.DeploymentHealthy {
		t.Fatalf("Rollback() = %#v", rolled)
	}
	if rolled.PreviousImage != "registry.local/weather:v2" {
		t.Errorf("previousImage after rollback = %q, want v2", rolled.PreviousImage)
	}

	// Retry on a healthy deployment is safe and resumes from the recorded image.
	retried, err := manager.Retry(ctx, "weather")
	if err != nil {
		t.Fatalf("Retry() error = %v", err)
	}
	if retried == nil || retried.Image != "registry.local/weather:v1" || retried.State != contracts.DeploymentHealthy {
		t.Fatalf("Retry() = %#v", retried)
	}
	recorded := driver.inputs()
	last := recorded[len(recorded)-1]
	if !last.Resume {
		t.Error("Retry() did not request resume semantics")
	}

	// Rollback with nothing to roll back to is a no-op that returns the record.
	driver.deployResult = DeployResult{ContainerID: "container-3", InternalURL: "http://10.0.0.2:8000/mcp"}
	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy(v1 again) error = %v", err)
	}
	if _, err := manager.Rollback(ctx, "weather"); err != nil {
		t.Fatalf("Rollback() on a fresh deployment error = %v", err)
	}
}

func TestDeploymentManagerReconcileAndPrepareRecovery(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{deployResult: DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy() error = %v", err)
	}

	driver.status = StatusUnhealthy
	if err := manager.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	stored, err := manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if stored.State != contracts.DeploymentUnhealthy || stored.Error != "runtime instance is unhealthy" {
		t.Fatalf("reconciled record = %#v", stored)
	}

	driver.status = StatusMissing
	if err := manager.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	stored, err = manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if stored.State != contracts.DeploymentError || stored.Error != "runtime instance is missing" {
		t.Fatalf("missing-instance record = %#v", stored)
	}
	if stored.InternalURL != "" || stored.ContainerID != "" {
		t.Errorf("missing instance kept runtime identity: %#v", stored)
	}

	if err := manager.PrepareRecovery(ctx); err != nil {
		t.Fatalf("PrepareRecovery() error = %v", err)
	}
	stored, err = manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if stored.State != contracts.DeploymentStarting || stored.Error != "" || stored.InternalURL != "" {
		t.Fatalf("recovered record = %#v", stored)
	}
}

func TestPrepareRecoveryReusesKnownContainerIdentity(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{deployResult: DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatal(err)
	}
	if err := manager.PrepareRecovery(ctx); err != nil {
		t.Fatal(err)
	}
	stored, err := manager.Get(ctx, "weather")
	if err != nil || stored.ContainerID != "container-1" || stored.State != contracts.DeploymentStarting {
		t.Fatalf("recovery record = %+v, %v", stored, err)
	}
	if _, err := manager.Retry(ctx, "weather"); err != nil {
		t.Fatal(err)
	}
	inputs := driver.inputs()
	last := inputs[len(inputs)-1]
	if !last.Resume || last.ResumeContainerID != "container-1" {
		t.Fatalf("retry input = %+v, want known container identity", last)
	}
}

// TestRestoreDesiredStateRetriesEveryRunningDeployment pins the startup recovery
// pass. PrepareRecovery only marks interrupted records as starting; without this
// pass a restart left every deployment marked "starting" forever and the
// instances were never recreated.
func TestRestoreDesiredStateRetriesEveryRunningDeployment(t *testing.T) {
	ctx := context.Background()
	catalog := dmSingleEndpointCatalog()
	driver := &dmFakeDriver{kind: "docker", deployResult: DeployResult{ContainerID: "c1", InternalURL: "http://10.0.0.2:8001/mcp"}}
	manager := newDMTestManager(t, catalog, driver)

	// Seed one record per state. Only the running ones may be restored.
	if _, err := manager.store.Load(ctx); err != nil {
		t.Fatalf("load: %v", err)
	}
	if _, err := manager.store.Mutate(ctx, func(document *DeploymentsDocument) error {
		seeded := func(state contracts.DeploymentState, image string) contracts.Deployment {
			return contracts.Deployment{
				State: state, Image: image, PreviousImage: image,
				Runtime: &contracts.McpRuntimeSpec{Port: 8001, McpPath: "/mcp"},
				RepoID:  "repo", McpID: "mcp", UpdatedAt: "2025-01-01T00:00:00Z",
			}
		}
		document.Deployments["starting"] = seeded(contracts.DeploymentStarting, "img:1")
		document.Deployments["healthy"] = seeded(contracts.DeploymentHealthy, "img:2")
		document.Deployments["errored"] = seeded(contracts.DeploymentError, "img:3")
		document.Deployments["stopped"] = seeded(contracts.DeploymentStopped, "img:4")
		document.Deployments["imageless"] = seeded(contracts.DeploymentError, "")
		return nil
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	if err := manager.RestoreDesiredState(ctx); err != nil {
		t.Fatalf("RestoreDesiredState: %v", err)
	}
	// Three recoverable records: starting, healthy and errored.
	if deploys, _ := driver.calls(); deploys != 3 {
		t.Fatalf("deploy calls = %d, want 3 (a stopped or imageless record is not restored)", deploys)
	}

	document := manager.store.Get()
	if document.Deployments["stopped"].State != contracts.DeploymentStopped {
		t.Errorf("a stopped deployment must stay stopped: %+v", document.Deployments["stopped"])
	}
	for _, id := range []string{"starting", "healthy", "errored"} {
		if got := document.Deployments[id].State; got != contracts.DeploymentHealthy {
			t.Errorf("%s state = %q, want healthy after restoration", id, got)
		}
	}
}

// TestRestoreDesiredStateReportsFailuresWithoutAborting is the failure half: one
// deployment that cannot come back must not stop the others, and the caller
// still learns that the pass was incomplete.
func TestRestoreDesiredStateReportsFailuresWithoutAborting(t *testing.T) {
	ctx := context.Background()
	catalog := dmSingleEndpointCatalog()
	driver := &dmFakeDriver{kind: "docker", deployErr: errors.New("runtime is gone")}
	manager := newDMTestManager(t, catalog, driver)

	if _, err := manager.store.Load(ctx); err != nil {
		t.Fatalf("load: %v", err)
	}
	if _, err := manager.store.Mutate(ctx, func(document *DeploymentsDocument) error {
		for _, id := range []string{"a", "b"} {
			document.Deployments[id] = contracts.Deployment{
				State: contracts.DeploymentStarting, Image: "img:" + id, PreviousImage: "img:" + id,
				Runtime: &contracts.McpRuntimeSpec{Port: 8001, McpPath: "/mcp"},
				RepoID:  "repo", McpID: "mcp", UpdatedAt: "2025-01-01T00:00:00Z",
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	err := manager.RestoreDesiredState(ctx)
	if err == nil {
		t.Fatal("an incomplete pass must be reported")
	}
	if !strings.Contains(err.Error(), "2 of 2") {
		t.Fatalf("error = %v, want it to count the failures", err)
	}
	// Both were attempted, and each failure is recorded on its own record.
	if deploys, _ := driver.calls(); deploys != 2 {
		t.Fatalf("deploy calls = %d, want both attempted", deploys)
	}
	for _, id := range []string{"a", "b"} {
		if got := manager.store.Get().Deployments[id].Error; !strings.Contains(got, "runtime is gone") {
			t.Errorf("%s error = %q, want the driver failure recorded", id, got)
		}
	}
}
