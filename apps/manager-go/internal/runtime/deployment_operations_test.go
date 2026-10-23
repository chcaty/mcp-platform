package runtime

import (
	"context"
	"errors"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestDeploymentManagerDeploySingleEndpoint(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{deployResult: DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)

	deployment, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v1"})
	if err != nil {
		t.Fatalf("Deploy() error = %v", err)
	}
	if deployment == nil {
		t.Fatal("Deploy() returned a nil deployment")
	}
	if deployment.State != contracts.DeploymentHealthy {
		t.Errorf("state = %q, want %q", deployment.State, contracts.DeploymentHealthy)
	}
	if deployment.InternalURL != "http://10.0.0.2:8000/mcp" {
		t.Errorf("internalUrl = %q", deployment.InternalURL)
	}
	if deployment.ContainerID != "container-1" {
		t.Errorf("containerId = %q, want container-1", deployment.ContainerID)
	}
	if deployment.ID != "weather" || deployment.McpID != "weather" || deployment.RepoID != "repo" {
		t.Errorf("identity = %q/%q/%q", deployment.ID, deployment.McpID, deployment.RepoID)
	}
	if deployment.Image != "registry.local/weather:v1" {
		t.Errorf("image = %q", deployment.Image)
	}
	if deployment.Driver != "docker" {
		t.Errorf("driver = %q, want docker", deployment.Driver)
	}
	if deployment.Runtime == nil || deployment.Runtime.Docker == nil || deployment.Runtime.Docker.Resources == nil {
		t.Fatalf("default deploy resources were not applied: %#v", deployment.Runtime)
	}
	if deployment.Runtime.Docker.Resources.Memory == "" {
		t.Error("default deploy resources have no memory limit")
	}
	if deploys, _ := driver.calls(); deploys != 1 {
		t.Fatalf("driver deploy calls = %d, want 1", deploys)
	}
	if driver.inputs()[0].Network != "mcp-internal" {
		t.Errorf("deploy network = %q, want mcp-internal", driver.inputs()[0].Network)
	}
	if driver.inputs()[0].ConfigRevision == "" {
		t.Error("deploy config revision is empty")
	}
	if driver.inputs()[0].Resume {
		t.Error("resume = true, want false")
	}
}

func TestPipelineDeployUsesBuildManifestAndDigest(t *testing.T) {
	ctx := context.Background()
	catalog := dmSingleEndpointCatalog()
	catalog.syncErr = errors.New("repository moved or unavailable")
	driver := &dmFakeDriver{deployResult: DeployResult{InternalURL: "http://10.0.0.2:9090/mcp"}}
	manager := newDMTestManager(t, catalog, driver)
	manifest := &contracts.CatalogMcp{
		RepoID: "repo", ID: "weather", Commit: "built-commit", ImageRepository: "registry.local/weather",
		Runtime: contracts.McpRuntimeSpec{Port: 9090, McpPath: "/mcp"},
	}
	digest := revisionDigest("a")
	deployment, err := manager.Deploy(ctx, DeployOptions{
		RepoID: "repo", McpID: "weather", Tag: "build-1", Digest: digest, Manifest: manifest,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.synced) != 0 {
		t.Fatalf("pipeline re-synced the repository: %v", catalog.synced)
	}
	if deployment.ManifestCommit != "built-commit" || deployment.Digest != digest {
		t.Fatalf("deployment lost build provenance: %+v", deployment)
	}
	inputs := driver.inputs()
	if len(inputs) != 1 || inputs[0].Image != "registry.local/weather@"+digest || inputs[0].Runtime.Port != 9090 {
		t.Fatalf("driver did not receive pinned image and runtime: %+v", inputs)
	}
}

func TestDeploymentManagerDeployMultiEndpoint(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{deployResult: DeployResult{ContainerID: "container-2", InternalURL: "http://10.0.0.3:8000"}}
	manager := newDMTestManager(t, dmMultiEndpointCatalog(), driver)

	deployment, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v2"})
	if err != nil {
		t.Fatalf("Deploy() error = %v", err)
	}
	if deployment == nil || deployment.State != contracts.DeploymentHealthy {
		t.Fatalf("deployment = %#v", deployment)
	}
	if len(deployment.Endpoints) != 2 {
		t.Fatalf("endpoints = %d, want 2", len(deployment.Endpoints))
	}
	if deployment.Endpoints[0].ID != "weather-mcp1" || deployment.Endpoints[1].ID != "weather-mcp2" {
		t.Errorf("endpoint ids = %q/%q", deployment.Endpoints[0].ID, deployment.Endpoints[1].ID)
	}
	// The gateway server ids of a multi-endpoint deployment are the endpoint
	// ids, not the deployment id.
	for _, endpointID := range []string{"weather-mcp1", "weather-mcp2"} {
		owner, err := manager.FindByServerID(ctx, endpointID)
		if err != nil {
			t.Fatalf("FindByServerID(%q) error = %v", endpointID, err)
		}
		if owner == nil || owner.ID != "weather" {
			t.Fatalf("FindByServerID(%q) = %#v, want deployment weather", endpointID, owner)
		}
	}
	// Endpoint routes are joined with the shared URL helper.
	if got := JoinMCPURL(deployment.InternalURL, deployment.Endpoints[0].Path); got != "http://10.0.0.3:8000/mcp1" {
		t.Errorf("JoinMCPURL() = %q", got)
	}
	if got := deploymentServerURL(deployment.InternalURL, deploymentServerCandidates(deployment)[1]); got != "http://10.0.0.3:8000/mcp2" {
		t.Errorf("deploymentServerURL() = %q", got)
	}
	// A custom deployment id cannot be honored for a multi-endpoint manifest.
	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v2", DeployID: "custom"}); err == nil {
		t.Fatal("expected a custom deployment id on a multi-endpoint MCP to be rejected")
	}
}

func TestDeploymentManagerFindByServerID(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{deployResult: DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)

	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy() error = %v", err)
	}
	owner, err := manager.FindByServerID(ctx, "weather")
	if err != nil {
		t.Fatalf("FindByServerID() error = %v", err)
	}
	if owner == nil || owner.ID != "weather" {
		t.Fatalf("FindByServerID(weather) = %#v", owner)
	}
	missing, err := manager.FindByServerID(ctx, "unknown")
	if err != nil {
		t.Fatalf("FindByServerID(unknown) error = %v", err)
	}
	if missing != nil {
		t.Fatalf("FindByServerID(unknown) = %#v, want nil", missing)
	}
}

func TestDeploymentManagerDeployFailureIsPersisted(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{deployErr: errors.New("boom")}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)

	// Mirroring the TypeScript manager, a runtime failure is recorded on the
	// deployment and returned as the result, not as an error.
	deployment, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v1"})
	if err != nil {
		t.Fatalf("Deploy() error = %v, want the failure persisted on the record", err)
	}
	if deployment == nil {
		t.Fatal("Deploy() returned a nil deployment")
	}
	if deployment.State != contracts.DeploymentError {
		t.Errorf("state = %q, want %q", deployment.State, contracts.DeploymentError)
	}
	if deployment.Error != "boom" {
		t.Errorf("error = %q, want boom", deployment.Error)
	}
	stored, err := manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if stored == nil || stored.State != contracts.DeploymentError || stored.Error != "boom" {
		t.Fatalf("persisted record = %#v", stored)
	}

	// Unknown MCPs and invalid ids are reported as errors.
	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "missing", Tag: "v1"}); err == nil {
		t.Error("expected an error for an unknown MCP")
	}
	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v1", DeployID: "bad id"}); err == nil {
		t.Error("expected an error for an invalid deployment id")
	}
}

func TestDeploymentManagerOperationLog(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{deployResult: DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy() error = %v", err)
	}

	lines, err := manager.ReadLog(ctx, "weather", 0)
	if err != nil {
		t.Fatalf("ReadLog() error = %v", err)
	}
	if len(lines) != 2 {
		t.Fatalf("ReadLog() = %#v, want 2 lines", lines)
	}
	if lines[0] != "[deploy] start registry.local/weather:v1" {
		t.Errorf("first log line = %q", lines[0])
	}
	if lines[1] != "[deploy] healthy at http://10.0.0.2:8000/mcp" {
		t.Errorf("second log line = %q", lines[1])
	}

	slice, err := manager.ReadLogSlice(ctx, "weather", 1, 1)
	if err != nil {
		t.Fatalf("ReadLogSlice() error = %v", err)
	}
	if slice.Total != 2 {
		t.Errorf("total = %d, want 2", slice.Total)
	}
	if len(slice.Lines) != 1 || slice.Lines[0] != "[deploy] healthy at http://10.0.0.2:8000/mcp" {
		t.Errorf("slice = %#v", slice.Lines)
	}

	// A deployment that never logged reads as an empty result, not an error.
	missing, err := manager.ReadLog(ctx, "unknown", 0)
	if err != nil {
		t.Fatalf("ReadLog(unknown) error = %v", err)
	}
	if len(missing) != 0 {
		t.Errorf("ReadLog(unknown) = %#v, want empty", missing)
	}
}

func TestDeploymentManagerRemoveAndForget(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{deployResult: DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)

	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy() error = %v", err)
	}

	removed, err := manager.Remove(ctx, "weather", false)
	if err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if removed == nil || removed.State != contracts.DeploymentStopped {
		t.Fatalf("Remove() = %#v, want a stopped record", removed)
	}
	if removed.InternalURL != "" || removed.ContainerID != "" {
		t.Errorf("Remove() kept runtime identity: %#v", removed)
	}
	stored, err := manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if stored == nil || stored.State != contracts.DeploymentStopped {
		t.Fatalf("Get() after Remove = %#v", stored)
	}

	forgotten, err := manager.Forget(ctx, "weather", false)
	if err != nil {
		t.Fatalf("Forget() error = %v", err)
	}
	if forgotten == nil || forgotten.State != contracts.DeploymentStopped {
		t.Fatalf("Forget() = %#v, want the pre-deletion snapshot", forgotten)
	}
	gone, err := manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() after Forget error = %v", err)
	}
	if gone != nil {
		t.Fatalf("Get() after Forget = %#v, want nil", gone)
	}
	if _, removes := driver.calls(); removes != 2 {
		t.Errorf("driver remove calls = %d, want 2", removes)
	}
}
