package deploy

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/runtime"
)

func TestDeploymentManagerRemoveAndForget(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{deployResult: runtime.DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)

	if _, err := manager.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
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

type interruptedRemovalDriver struct {
	*dmFakeDriver
	cancel context.CancelFunc
}

func (d *interruptedRemovalDriver) Remove(ctx context.Context, id string, options runtime.RemoveOptions) error {
	err := d.dmFakeDriver.Remove(ctx, id, options)
	d.cancel()
	return err
}

func TestInterruptedRemovalDoesNotRestoreTheInstance(t *testing.T) {
	for _, forget := range []bool{false, true} {
		name := "remove"
		if forget {
			name = "forget"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			driver := &interruptedRemovalDriver{dmFakeDriver: &dmFakeDriver{}, cancel: cancel}
			m := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
			first, err := m.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: "v1"})
			if err != nil {
				t.Fatal(err)
			}
			if forget {
				_, _ = m.Forget(ctx, first.ID, false)
			} else {
				_, _ = m.Remove(ctx, first.ID, false)
			}
			// Start again with the same durable state and a fresh Manager.
			recovered := newDMTestManager(t, dmSingleEndpointCatalog(), driver, func(o *Options) { o.Store = m.store })
			if err := recovered.PrepareRecovery(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := recovered.RestoreDesiredState(t.Context()); err != nil {
				t.Fatal(err)
			}
			if deploys, removes := driver.calls(); deploys != 1 || removes != 1 {
				t.Fatalf("interrupted removal: deploy calls=%d, remove calls=%d", deploys, removes)
			}
			stored, err := recovered.Get(t.Context(), first.ID)
			if err != nil || (stored != nil && stored.State != contracts.DeploymentStopped) {
				t.Fatalf("recovered state: %+v, %v", stored, err)
			}
		})
	}
}

// TestDeploymentManagerPurgeStorageUsesDeployedSnapshot pins the two properties
// that make a storage purge safe: it is opt-in, and the volumes it targets come
// from the record's runtime snapshot rather than from the current mcp.yaml.
func TestDeploymentManagerPurgeStorageUsesDeployedSnapshot(t *testing.T) {
	ctx := context.Background()
	entry := &contracts.CatalogMcp{
		RepoID:          "repo",
		ID:              "weather",
		DisplayName:     "Weather",
		ImageRepository: "registry.local/weather",
		Runtime: contracts.McpRuntimeSpec{
			Port:    8000,
			McpPath: "/mcp",
			Docker: &contracts.McpDockerRuntime{
				Volumes: map[string]contracts.McpVolumeSpec{
					"data":  {Path: "/data", Size: "10Gi"},
					"cache": contracts.NewVolumeSpec("/cache"),
				},
			},
		},
	}
	driver := &dmFakeDriver{deployResult: runtime.DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}}
	manager := newDMTestManager(t, newDMFakeCatalog(entry), driver)

	if _, err := manager.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy() error = %v", err)
	}
	// The operator edits mcp.yaml afterwards. A purge must still name what was
	// actually deployed: the current manifest is a different volume set.
	entry.Runtime.Docker.Volumes = map[string]contracts.McpVolumeSpec{"data": contracts.NewVolumeSpec("/data")}

	if _, err := manager.Remove(ctx, "weather", false); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	options := driver.removeOptions()
	if len(options) != 1 {
		t.Fatalf("remove calls = %d, want 1", len(options))
	}
	if options[0].PurgeStorage {
		t.Error("a plain remove asked to destroy storage")
	}
	wantVolumes := []string{"cache", "data"}
	if !reflect.DeepEqual(options[0].Volumes, wantVolumes) {
		t.Errorf("volumes = %v, want the deployed snapshot %v", options[0].Volumes, wantVolumes)
	}

	if _, err := manager.Forget(ctx, "weather", true); err != nil {
		t.Fatalf("Forget() error = %v", err)
	}
	options = driver.removeOptions()
	if len(options) != 2 {
		t.Fatalf("remove calls = %d, want 2", len(options))
	}
	if !options[1].PurgeStorage {
		t.Error("Forget(purgeStorage=true) did not ask the driver to purge storage")
	}
}

// forgetRetryDriver fails its first N teardowns and succeeds afterwards, so a
// test can see both the refusal to forget a record whose storage purge failed
// and the retry that then completes it.
type forgetRetryDriver struct {
	*dmFakeDriver
	failuresLeft int
	failure      error
}

func (d *forgetRetryDriver) Remove(ctx context.Context, id string, options runtime.RemoveOptions) error {
	recorded := d.dmFakeDriver.Remove(ctx, id, options)
	if d.failuresLeft > 0 {
		d.failuresLeft--
		return d.failure
	}
	return recorded
}

// TestForgetKeepsTheRecordWhenPurgeFailsAndRetries pins Defect 3: a
// `?purgeStorage=true` delete whose teardown failed must NOT drop the deployment
// record. Dropping it makes the failure unrecoverable — the next DELETE resolves
// through FindByServerID, finds nothing and returns a 404 no-op while the
// volumes are still there. Keeping the record (and its operation log) leaves the
// state retryable, and the retry re-runs the teardown.
func TestForgetKeepsTheRecordWhenPurgeFailsAndRetries(t *testing.T) {
	ctx := context.Background()
	purgeFailure := errors.New("deleting persistentvolumeclaims of weather: forbidden")
	driver := &forgetRetryDriver{
		dmFakeDriver: &dmFakeDriver{deployResult: runtime.DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}},
		failuresLeft: 1,
		failure:      purgeFailure,
	}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
	if _, err := manager.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy() error = %v", err)
	}

	forgotten, err := manager.Forget(ctx, "weather", true)
	if !errors.Is(err, purgeFailure) {
		t.Fatalf("Forget() error = %v, want %v", err, purgeFailure)
	}
	if forgotten == nil {
		t.Fatal("Forget() returned no deployment next to the error: the response body would lose the audit detail")
	}
	survived, err := manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() after the failed purge error = %v", err)
	}
	if survived == nil {
		t.Fatal("a failed purge dropped the record: the retry DELETE would be a 404 no-op")
	}
	// Kept as `stopped`: the instance is gone, and a record that still looked
	// like desired state would be redeployed by RestoreDesiredState at the next
	// start — resurrecting the MCP the operator just deleted.
	if survived.State != contracts.DeploymentStopped {
		t.Fatalf("record state = %q, want %q so a restart does not redeploy it", survived.State, contracts.DeploymentStopped)
	}
	logs, err := manager.ReadLog(ctx, "weather", 0)
	if err != nil {
		t.Fatalf("ReadLog() error = %v", err)
	}
	if joined := strings.Join(logs, "\n"); !strings.Contains(joined, "purge failed") || !strings.Contains(joined, purgeFailure.Error()) {
		t.Fatalf("operation log = %#v, want the failed purge recorded", logs)
	}

	// The second forget retries the teardown; now that it succeeds the record
	// and the operation log go away together.
	forgotten, err = manager.Forget(ctx, "weather", true)
	if err != nil {
		t.Fatalf("second Forget() error = %v", err)
	}
	if forgotten == nil {
		t.Fatal("second Forget() returned no deployment")
	}
	gone, err := manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() after the retry error = %v", err)
	}
	if gone != nil {
		t.Fatalf("second Forget() kept the record: %#v", gone)
	}
	if _, removes := driver.calls(); removes != 2 {
		t.Fatalf("driver remove calls = %d, want 2 (the retry must reach the driver)", removes)
	}
	options := driver.removeOptions()
	if len(options) != 2 || !options[0].PurgeStorage || !options[1].PurgeStorage {
		t.Fatalf("remove options = %+v, want two storage purges", options)
	}

	// The `purge=false` path is deliberately unchanged: with no storage to lose,
	// a failed teardown still drops the record so a broken runtime cannot leave
	// an undeletable entry.
	t.Run("purge=false still drops the record", func(t *testing.T) {
		failing := &dmFakeDriver{
			deployResult: runtime.DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"},
			removeErr:    errors.New("container engine unavailable"),
		}
		other := newDMTestManager(t, dmSingleEndpointCatalog(), failing)
		if _, err := other.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
			t.Fatalf("Deploy() error = %v", err)
		}
		if _, err := other.Forget(ctx, "weather", false); err == nil {
			t.Fatal("Forget(purgeStorage=false) swallowed the teardown failure")
		}
		stored, err := other.Get(ctx, "weather")
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if stored != nil {
			t.Fatalf("purge=false kept the record: %#v", stored)
		}
	})
}
