package runtime

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

// dmFakeCatalog is an in-memory CatalogLookup for the deployment manager tests.
type dmFakeCatalog struct {
	mcps          map[string]*contracts.CatalogMcp
	checkouts     map[string]string
	synced        []string
	syncErr       error
	checkoutError string
}

func newDMFakeCatalog(mcps ...*contracts.CatalogMcp) *dmFakeCatalog {
	catalog := &dmFakeCatalog{
		mcps:      make(map[string]*contracts.CatalogMcp, len(mcps)),
		checkouts: map[string]string{},
	}
	for _, mcp := range mcps {
		catalog.mcps[mcp.RepoID+"\x00"+mcp.ID] = mcp
		catalog.checkouts[mcp.RepoID] = filepath.Join("/checkouts", mcp.RepoID)
	}
	return catalog
}

// Sync records the repositories a deploy asked to refresh.
func (c *dmFakeCatalog) Sync(_ context.Context, ids []string) error {
	if c.syncErr != nil {
		return c.syncErr
	}
	c.synced = append(c.synced, ids...)
	return nil
}

func (c *dmFakeCatalog) FindMcp(_ context.Context, repoID, mcpID string) (*contracts.CatalogMcp, error) {
	entry, ok := c.mcps[repoID+"\x00"+mcpID]
	if !ok {
		return nil, nil
	}
	copied := *entry
	return &copied, nil
}

func (c *dmFakeCatalog) CheckoutDirectory(repoID string) string { return c.checkouts[repoID] }

func (c *dmFakeCatalog) Get(_ context.Context, repoID string) (*contracts.CatalogEntryView, error) {
	directory, ok := c.checkouts[repoID]
	if !ok {
		return nil, nil
	}
	return &contracts.CatalogEntryView{
		Spec:     contracts.RepositorySpec{ID: repoID},
		Checkout: &contracts.RepositoryCheckout{Directory: directory, Error: c.checkoutError},
	}, nil
}

// dmFakeDriver is a scriptable Driver for the deployment manager tests.
type dmFakeDriver struct {
	kind         string
	deployResult DeployResult
	deployErr    error
	removeErr    error
	status       RuntimeStatus
	statusErr    error
	pods         []contracts.DeploymentPod
	podsErr      error
	logs         LogsResult
	logsErr      error

	// mu guards the counters below: RestoreDesiredState restores deployments
	// concurrently, so a driver stub that is only read afterwards must still be
	// safe to call from several goroutines.
	mu           sync.Mutex
	deployCalls  int
	removeCalls  int
	deployInputs []DeployInput
	removeInputs []RemoveOptions
}

// removeOptions returns a copy of the remove options the driver was given, so a
// test can assert what a teardown asked for.
func (d *dmFakeDriver) removeOptions() []RemoveOptions {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]RemoveOptions(nil), d.removeInputs...)
}

// calls reports how many deploys and removes the driver saw.
func (d *dmFakeDriver) calls() (deploys, removes int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.deployCalls, d.removeCalls
}

// inputs returns a copy of the recorded deploy inputs.
func (d *dmFakeDriver) inputs() []DeployInput {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]DeployInput(nil), d.deployInputs...)
}

func (d *dmFakeDriver) Kind() string {
	if d.kind == "" {
		return "docker"
	}
	return d.kind
}

func (d *dmFakeDriver) Deploy(_ context.Context, input DeployInput) (DeployResult, error) {
	d.mu.Lock()
	d.deployCalls++
	d.deployInputs = append(d.deployInputs, input)
	d.mu.Unlock()
	if d.deployErr != nil {
		return DeployResult{}, d.deployErr
	}
	return d.deployResult, nil
}

func (d *dmFakeDriver) Remove(_ context.Context, _ string, options RemoveOptions) error {
	d.mu.Lock()
	d.removeCalls++
	d.removeInputs = append(d.removeInputs, options)
	d.mu.Unlock()
	return d.removeErr
}

func (d *dmFakeDriver) Status(_ context.Context, _ string) (RuntimeStatus, error) {
	if d.statusErr != nil {
		return "", d.statusErr
	}
	if d.status == "" {
		return StatusHealthy, nil
	}
	return d.status, nil
}

func (d *dmFakeDriver) Logs(_ context.Context, _ string, _ LogsOptions) (LogsResult, error) {
	if d.logsErr != nil {
		return LogsResult{}, d.logsErr
	}
	return d.logs, nil
}

func (d *dmFakeDriver) ListPods(_ context.Context, _ string, _ contracts.McpRuntimeSpec) ([]contracts.DeploymentPod, error) {
	if d.podsErr != nil {
		return nil, d.podsErr
	}
	return d.pods, nil
}

// newDMTestManager builds a manager over a file-backed store in a temp dir, so
// the tests never touch the real platform data directory.
func newDMTestManager(t *testing.T, catalog CatalogLookup, driver Driver, configure ...func(*DeploymentManagerOptions)) *DeploymentManager {
	t.Helper()
	options := DeploymentManagerOptions{
		Store: database.NewFileDocStore[DeploymentsDocument](
			filepath.Join(t.TempDir(), "deployments.json"),
			CreateDefaultDeployments,
			NormalizeDeploymentsDocument,
		),
		Driver:       driver,
		Catalog:      catalog,
		LogDirectory: filepath.Join(t.TempDir(), "deploy-logs"),
	}
	for _, apply := range configure {
		apply(&options)
	}
	return NewDeploymentManager(options)
}

func dmSingleEndpointCatalog() *dmFakeCatalog {
	return newDMFakeCatalog(&contracts.CatalogMcp{
		RepoID:          "repo",
		ID:              "weather",
		DisplayName:     "Weather",
		ImageRepository: "registry.local/weather",
		Runtime:         contracts.McpRuntimeSpec{Port: 8000, McpPath: "/mcp"},
	})
}

func dmMultiEndpointCatalog() *dmFakeCatalog {
	return newDMFakeCatalog(&contracts.CatalogMcp{
		RepoID:          "repo",
		ID:              "weather",
		DisplayName:     "Weather",
		ImageRepository: "registry.local/weather",
		Runtime:         contracts.McpRuntimeSpec{Port: 8000},
		Endpoints: []contracts.McpEndpoint{
			{ID: "weather-mcp1", DisplayName: "Weather 1", Path: "/mcp1"},
			{ID: "weather-mcp2", DisplayName: "Weather 2", Path: "/mcp2"},
		},
	})
}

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
	if got := JoinMcpURL(deployment.InternalURL, deployment.Endpoints[0].Path); got != "http://10.0.0.3:8000/mcp1" {
		t.Errorf("JoinMcpURL() = %q", got)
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

func TestNormalizeEnvOverrides(t *testing.T) {
	t.Run("literal secret and remove", func(t *testing.T) {
		overrides, message := NormalizeEnvOverrides(map[string]any{
			"LITERAL": map[string]any{"kind": "literal", "value": "value"},
			"SECRET":  map[string]any{"kind": "secret", "secretRef": "  env:TOKEN  "},
			"REMOVED": map[string]any{"kind": "remove"},
		})
		if message != "" {
			t.Fatalf("message = %q, want none", message)
		}
		if len(overrides) != 3 {
			t.Fatalf("overrides = %#v", overrides)
		}
		if overrides["LITERAL"].Kind != "literal" || overrides["LITERAL"].Value != "value" {
			t.Errorf("LITERAL = %#v", overrides["LITERAL"])
		}
		if overrides["SECRET"].Kind != "secret" || overrides["SECRET"].SecretRef != "env:TOKEN" {
			t.Errorf("SECRET = %#v", overrides["SECRET"])
		}
		if overrides["REMOVED"].Kind != "remove" {
			t.Errorf("REMOVED = %#v", overrides["REMOVED"])
		}
	})

	t.Run("typed overrides are accepted", func(t *testing.T) {
		overrides, message := NormalizeEnvOverrides(contracts.DeploymentEnvOverrides{
			"FOO": {Kind: "literal", Value: "bar"},
			"BAZ": {Kind: "secret", SecretRef: "env:BAZ"},
		})
		if message != "" || len(overrides) != 2 {
			t.Fatalf("overrides = %#v, message = %q", overrides, message)
		}
	})

	t.Run("an omitted field is no overrides", func(t *testing.T) {
		overrides, message := NormalizeEnvOverridesField(nil, true)
		if overrides != nil || message != "" {
			t.Fatalf("overrides = %#v, message = %q", overrides, message)
		}
	})

	t.Run("an explicit null is rejected", func(t *testing.T) {
		// Only `undefined` means "no overrides" in the TypeScript normaliser; a
		// null body is a client error, and a Go map reports both as a nil value.
		if _, message := NormalizeEnvOverridesField(nil, false); message != "envOverrides must be an object" {
			t.Fatalf("message = %q, want the null rejection", message)
		}
		if _, message := NormalizeEnvOverrides(nil); message != "envOverrides must be an object" {
			t.Fatalf("message = %q, want the null rejection", message)
		}
	})

	t.Run("non object is rejected", func(t *testing.T) {
		if _, message := NormalizeEnvOverrides([]any{"FOO"}); message != "envOverrides must be an object" {
			t.Fatalf("message = %q", message)
		}
	})

	t.Run("bad name is rejected", func(t *testing.T) {
		_, message := NormalizeEnvOverrides(map[string]any{"1BAD": map[string]any{"kind": "remove"}})
		if message != "Invalid environment variable name \"1BAD\"" {
			t.Fatalf("message = %q", message)
		}
	})

	t.Run("invalid override is rejected", func(t *testing.T) {
		_, message := NormalizeEnvOverrides(map[string]any{"FOO": "not-an-override"})
		if message != "Invalid override for environment variable \"FOO\"" {
			t.Fatalf("message = %q", message)
		}
	})

	t.Run("oversized literal is rejected", func(t *testing.T) {
		_, message := NormalizeEnvOverrides(map[string]any{
			"BIG": map[string]any{"kind": "literal", "value": strings.Repeat("x", maxEnvOverrideLiteralBytes+1)},
		})
		if message != "Environment variable \"BIG\" is too large" {
			t.Fatalf("message = %q", message)
		}
		// The boundary value is accepted.
		overrides, message := NormalizeEnvOverrides(map[string]any{
			"BIG": map[string]any{"kind": "literal", "value": strings.Repeat("x", maxEnvOverrideLiteralBytes)},
		})
		if message != "" || len(overrides) != 1 {
			t.Fatalf("boundary literal rejected: message = %q", message)
		}
	})

	t.Run("more than 128 variables is rejected", func(t *testing.T) {
		many := make(map[string]any, maxEnvOverrideVariables+1)
		for index := 0; index <= maxEnvOverrideVariables; index++ {
			many[fmt.Sprintf("VAR_%d", index)] = map[string]any{"kind": "remove"}
		}
		_, message := NormalizeEnvOverrides(many)
		if message != "envOverrides cannot contain more than 128 variables" {
			t.Fatalf("message = %q", message)
		}

		exact := make(map[string]any, maxEnvOverrideVariables)
		for index := 0; index < maxEnvOverrideVariables; index++ {
			exact[fmt.Sprintf("VAR_%d", index)] = map[string]any{"kind": "remove"}
		}
		overrides, message := NormalizeEnvOverrides(exact)
		if message != "" || len(overrides) != maxEnvOverrideVariables {
			t.Fatalf("128 variables rejected: message = %q, len = %d", message, len(overrides))
		}
	})
}

func TestApplyEnvironmentOverrides(t *testing.T) {
	t.Setenv("DM_TEST_SECRET", "s3cr3t")

	result, err := ApplyEnvironmentOverrides(
		map[string]string{"KEEP": "1", "DROP": "2", "CHANGE": "old"},
		contracts.DeploymentEnvOverrides{
			"KEEP":   {Kind: "literal", Value: "kept"},
			"DROP":   {Kind: "remove"},
			"CHANGE": {Kind: "secret", SecretRef: "env:DM_TEST_SECRET"},
			"ADD":    {Kind: "literal", Value: "added"},
		},
	)
	if err != nil {
		t.Fatalf("ApplyEnvironmentOverrides() error = %v", err)
	}
	if result["KEEP"] != "kept" {
		t.Errorf("KEEP = %q, want kept", result["KEEP"])
	}
	if _, ok := result["DROP"]; ok {
		t.Errorf("DROP = %q, want removed", result["DROP"])
	}
	if result["CHANGE"] != "s3cr3t" {
		t.Errorf("CHANGE = %q, want the resolved secret", result["CHANGE"])
	}
	if result["ADD"] != "added" {
		t.Errorf("ADD = %q, want added", result["ADD"])
	}

	if _, err := ApplyEnvironmentOverrides(nil, contracts.DeploymentEnvOverrides{
		"X": {Kind: "secret", SecretRef: "env:DM_TEST_MISSING_SECRET"},
	}); err == nil {
		t.Fatal("expected an error for an unavailable secret")
	}
}

func TestSameDeploymentPodsIgnoresOrder(t *testing.T) {
	first := contracts.DeploymentPod{PodID: "a", URL: "http://10.0.0.1:8000", Status: contracts.PodStatusReady}
	second := contracts.DeploymentPod{PodID: "b", URL: "http://10.0.0.2:8000", Status: contracts.PodStatusReady}

	if !sameDeploymentPods(nil, nil) {
		t.Error("nil pods should compare equal")
	}
	if !sameDeploymentPods([]contracts.DeploymentPod{first, second}, []contracts.DeploymentPod{second, first}) {
		t.Error("reordered pods should compare equal")
	}
	if sameDeploymentPods([]contracts.DeploymentPod{first, second}, nil) {
		t.Error("a shorter list should not compare equal")
	}
	if sameDeploymentPods([]contracts.DeploymentPod{first, second}, []contracts.DeploymentPod{first}) {
		t.Error("a different length should not compare equal")
	}
	draining := second
	draining.Status = contracts.PodStatusDraining
	if sameDeploymentPods([]contracts.DeploymentPod{first, second}, []contracts.DeploymentPod{first, draining}) {
		t.Error("a changed pod status should not compare equal")
	}
}

func TestDeploymentManagerRefreshPodsIgnoresReordering(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{deployResult: DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)

	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy() error = %v", err)
	}

	first := contracts.DeploymentPod{PodID: "pod-a", URL: "http://10.0.0.1:8000", Status: contracts.PodStatusReady}
	second := contracts.DeploymentPod{PodID: "pod-b", URL: "http://10.0.0.2:8000", Status: contracts.PodStatusReady}
	driver.pods = []contracts.DeploymentPod{first, second}

	changed, err := manager.refreshPods(ctx, true, time.Second)
	if err != nil {
		t.Fatalf("refreshPods() error = %v", err)
	}
	if !changed {
		t.Fatal("first replica read should have changed the topology")
	}
	stored, err := manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if len(stored.Pods) != 2 {
		t.Fatalf("pods = %#v, want 2", stored.Pods)
	}
	updatedAt := stored.UpdatedAt

	// A reordered listing must not bump the snapshot revision.
	driver.pods = []contracts.DeploymentPod{second, first}
	changed, err = manager.refreshPods(ctx, true, time.Second)
	if err != nil {
		t.Fatalf("refreshPods() error = %v", err)
	}
	if changed {
		t.Fatal("a reordered replica listing must not count as a change")
	}
	stored, err = manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if stored.Pods[0].PodID != "pod-a" {
		t.Errorf("persisted pod order changed: %#v", stored.Pods)
	}
	if stored.UpdatedAt != updatedAt {
		t.Errorf("updatedAt changed on a no-op refresh: %q -> %q", updatedAt, stored.UpdatedAt)
	}

	// A genuinely new replica set is a change.
	third := contracts.DeploymentPod{PodID: "pod-c", URL: "http://10.0.0.3:8000", Status: contracts.PodStatusReady}
	driver.pods = []contracts.DeploymentPod{first, second, third}
	changed, err = manager.refreshPods(ctx, true, time.Second)
	if err != nil {
		t.Fatalf("refreshPods() error = %v", err)
	}
	if !changed {
		t.Fatal("a new replica should count as a change")
	}
	stored, err = manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if len(stored.Pods) != 3 {
		t.Fatalf("pods = %#v, want 3", stored.Pods)
	}
}

func TestDeploymentManagerRefreshPodsClearsStaleList(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{
		deployResult: DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"},
		pods:         []contracts.DeploymentPod{{PodID: "pod-a", URL: "http://10.0.0.1:8000", Status: contracts.PodStatusReady}},
	}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy() error = %v", err)
	}
	if _, err := manager.refreshPods(ctx, true, time.Second); err != nil {
		t.Fatalf("refreshPods() error = %v", err)
	}
	stored, err := manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if len(stored.Pods) != 1 {
		t.Fatalf("pods = %#v, want 1", stored.Pods)
	}

	// Once the instance loses its address, the stale replica list is cleared so
	// the Gateway falls back to internalUrl.
	driver.status = StatusError
	if err := manager.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	changed, err := manager.refreshPods(ctx, true, time.Second)
	if err != nil {
		t.Fatalf("refreshPods() error = %v", err)
	}
	if changed {
		t.Fatal("reconcile already cleared the stale replica list")
	}
	stored, err = manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if len(stored.Pods) != 0 {
		t.Fatalf("pods = %#v, want cleared", stored.Pods)
	}
}

func TestDeploymentManagerRefreshPodsIsThrottled(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{
		deployResult: DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"},
		pods:         []contracts.DeploymentPod{{PodID: "pod-a", URL: "http://10.0.0.1:8000", Status: contracts.PodStatusReady}},
	}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy() error = %v", err)
	}
	if err := manager.RefreshPods(ctx); err != nil {
		t.Fatalf("RefreshPods() error = %v", err)
	}
	stored, err := manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if len(stored.Pods) != 1 {
		t.Fatalf("pods = %#v, want 1", stored.Pods)
	}
	// An immediate second call is throttled: no error, no change.
	if err := manager.RefreshPods(ctx); err != nil {
		t.Fatalf("throttled RefreshPods() error = %v", err)
	}
}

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

func TestLocalRuntimeConfigStore(t *testing.T) {
	ctx := context.Background()
	store := database.NewFileDocStore[LocalRuntimeConfigDocument](
		filepath.Join(t.TempDir(), "local-runtime.json"),
		CreateDefaultLocalRuntimeConfig,
		NormalizeLocalRuntimeConfig,
	)
	config := NewLocalRuntimeConfigStore(store)
	if err := config.Load(ctx); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got := config.Get("service-a"); got != nil {
		t.Fatalf("Get() on an unknown service = %#v", got)
	}
	overrides := contracts.DeploymentEnvOverrides{"FOO": {Kind: "literal", Value: "bar"}}
	if err := config.Set(ctx, "service-a", overrides); err != nil {
		t.Fatalf("Set() error = %v", err)
	}
	stored := config.Get("service-a")
	if stored == nil || (*stored)["FOO"].Value != "bar" {
		t.Fatalf("Get() = %#v", stored)
	}
	if err := config.Set(ctx, "service-a", nil); err != nil {
		t.Fatalf("Set(nil) error = %v", err)
	}
	if got := config.Get("service-a"); got != nil {
		t.Fatalf("Get() after clearing = %#v", got)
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

// TestDeploySyncsTheRepositoryFirst pins the missing sync: deploy() logged
// nothing and read the last scan's entry, so it could deploy a stale commit or
// report "MCP not found" for a repository that had simply never been cloned.
func TestDeploySyncsTheRepositoryFirst(t *testing.T) {
	ctx := context.Background()
	catalog := dmSingleEndpointCatalog()
	driver := &dmFakeDriver{kind: "docker", deployResult: DeployResult{ContainerID: "c1", InternalURL: "http://10.0.0.2:8001/mcp"}}
	manager := newDMTestManager(t, catalog, driver)

	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "t1"}); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if len(catalog.synced) != 1 || catalog.synced[0] != "repo" {
		t.Fatalf("synced = %v, want the deployed repository", catalog.synced)
	}
}

func TestDirectDeployRejectsStaleCatalogAfterSyncFailure(t *testing.T) {
	catalog := dmSingleEndpointCatalog()
	catalog.checkoutError = "Git is offline"
	driver := &dmFakeDriver{}
	manager := newDMTestManager(t, catalog, driver)
	if _, err := manager.Deploy(context.Background(), DeployOptions{RepoID: "repo", McpID: "weather", Tag: "old"}); err == nil {
		t.Fatal("direct deployment used the last good manifest after sync failed")
	}
	if deploys, _ := driver.calls(); deploys != 0 {
		t.Fatalf("driver was called %d times", deploys)
	}
}

// TestRefreshPodsForcedBypassesTheThrottle pins the topology tick's contract.
//
// The publish path throttles replica reads so a burst of publishes does not
// become one runtime API call each. The periodic tick exists precisely to observe
// a change no publish triggered, so a publish moments earlier must not suppress
// it — otherwise a Pod replaced by the scheduler stays invisible for a full
// interval and the Gateway keeps routing to it.
func TestRefreshPodsForcedBypassesTheThrottle(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{deployResult: DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)

	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	driver.pods = []contracts.DeploymentPod{
		{PodID: "pod-a", URL: "http://10.0.0.1:8000", Status: contracts.PodStatusReady},
	}

	// A throttled read observes the first topology.
	if err := manager.RefreshPods(ctx); err != nil {
		t.Fatalf("RefreshPods: %v", err)
	}
	// A second throttled read immediately after is suppressed.
	if changed, err := manager.refreshPods(ctx, false, time.Hour); err != nil || changed {
		t.Fatalf("throttled refresh = %v, %v; want no change", changed, err)
	}

	// The topology moves, and the forced read sees it right away.
	driver.pods = []contracts.DeploymentPod{
		{PodID: "pod-a", URL: "http://10.0.0.1:8000", Status: contracts.PodStatusReady},
		{PodID: "pod-b", URL: "http://10.0.0.2:8000", Status: contracts.PodStatusReady},
	}
	changed, err := manager.RefreshPodsForced(ctx)
	if err != nil {
		t.Fatalf("RefreshPodsForced: %v", err)
	}
	if !changed {
		t.Fatal("a forced refresh must observe a topology change immediately")
	}
	stored, err := manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(stored.Pods) != 2 {
		t.Fatalf("pods = %#v, want the new replica", stored.Pods)
	}
}
