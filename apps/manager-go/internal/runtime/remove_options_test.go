package runtime

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/mcp-platform/contracts"
	mobyclient "github.com/moby/moby/client"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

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
	driver := &dmFakeDriver{deployResult: DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}}
	manager := newDMTestManager(t, newDMFakeCatalog(entry), driver)

	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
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

// TestDockerRemoveVolumePurge pins the docker teardown: the default removes only
// the container, and a purge removes exactly the names dockerVolumeName composes
// — never a bare volume key, because those were shared between instances.
//
// 旧版本按 `docker volume rm …` 命令行切片断言；驱动现在直接调用 Engine API，
// 所以断言改为 fakeDocker 记录下来的卷名与 ContainerRemoveOptions，覆盖面不变。
func TestDockerRemoveVolumePurge(t *testing.T) {
	volumeFailure := errors.New("volume is in use")
	dataVolume := dockerVolumeName("weather", "data")
	cacheVolume := dockerVolumeName("weather", "cache")
	cases := []struct {
		name         string
		options      RemoveOptions
		volumeError  error
		wantVolumes  []string
		wantError    bool
		wantErrorNum int
	}{
		{
			name:    "default keeps the volumes",
			options: RemoveOptions{Volumes: []string{"data"}},
		},
		{
			name:        "purge removes the composed names only",
			options:     RemoveOptions{PurgeStorage: true, Volumes: []string{"data", "cache"}},
			wantVolumes: []string{dataVolume, cacheVolume},
		},
		{
			name:        "a volume that is already gone is not a failure",
			options:     RemoveOptions{PurgeStorage: true, Volumes: []string{"data"}},
			volumeError: cerrdefs.ErrNotFound,
			wantVolumes: []string{dataVolume},
		},
		{
			name:         "any other volume failure is reported",
			options:      RemoveOptions{PurgeStorage: true, Volumes: []string{"data"}},
			volumeError:  volumeFailure,
			wantVolumes:  []string{dataVolume},
			wantError:    true,
			wantErrorNum: 1,
		},
		{
			// errors.Join：多个卷同时失败时每个失败都要出现在错误里，不能被最后一个
			// 覆盖掉。
			name:         "every failing volume is joined into one error",
			options:      RemoveOptions{PurgeStorage: true, Volumes: []string{"data", "cache"}},
			volumeError:  volumeFailure,
			wantVolumes:  []string{dataVolume, cacheVolume},
			wantError:    true,
			wantErrorNum: 2,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fake := &fakeDocker{}
			if testCase.volumeError != nil {
				fake.volumeRemove = func(_ context.Context, _ string, _ mobyclient.VolumeRemoveOptions) (mobyclient.VolumeRemoveResult, error) {
					return mobyclient.VolumeRemoveResult{}, testCase.volumeError
				}
			}
			driver, err := NewDockerDriver(DockerDriverOptions{Client: fake})
			if err != nil {
				t.Fatalf("NewDockerDriver: %v", err)
			}
			err = driver.Remove(context.Background(), "weather", testCase.options)
			if (err != nil) != testCase.wantError {
				t.Fatalf("Remove error = %v, wantError = %v", err, testCase.wantError)
			}
			if testCase.wantError && strings.Count(err.Error(), volumeFailure.Error()) != testCase.wantErrorNum {
				t.Fatalf("Remove error = %v, want %d joined failures", err, testCase.wantErrorNum)
			}
			// 容器始终被强制删除一次，且只有一次。
			if len(fake.removedContainers) != 1 || fake.removedContainers[0] != "mcp-weather" {
				t.Fatalf("container removes = %v, want [mcp-weather]", fake.removedContainers)
			}
			if len(fake.removeOptions) != 1 || !fake.removeOptions[0].Force {
				t.Fatalf("remove options = %+v, want Force", fake.removeOptions)
			}
			if !reflect.DeepEqual(fake.removedVolumes, testCase.wantVolumes) {
				t.Fatalf("removed volumes = %v, want %v", fake.removedVolumes, testCase.wantVolumes)
			}
			for _, name := range fake.removedVolumes {
				// The name must be the composed one for this instance's volume,
				// never a bare key (which may hold another instance's data) and
				// never a name that another (id, volume) pair could compose.
				if !strings.HasPrefix(name, "mcp-weather-") || !isLowerHex(name[strings.LastIndex(name, "-")+1:]) {
					t.Fatalf("purge targeted a name the create path did not compose: %q", name)
				}
			}
		})
	}
}

// TestKubernetesRemovePurgesPVCsByInstanceLabel pins the Kubernetes teardown: the
// default keeps the claims, and a purge selects by instance label so a PVC whose
// volume was renamed or dropped from mcp.yaml is reclaimed too — while another
// instance's claims stay untouched.
func TestKubernetesRemovePurgesPVCsByInstanceLabel(t *testing.T) {
	ctx := context.Background()
	claim := func(name, instance string) *corev1.PersistentVolumeClaim {
		return &corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ns", Labels: map[string]string{instanceLabel: instance}},
		}
	}
	client := fake.NewClientset(
		claim(k8sVolumeClaimName("weather", "data"), "weather"),
		// An orphan: the volume is no longer declared by any manifest.
		claim("mcp-weather-old", "weather"),
		claim("mcp-report-data", "report"),
	)
	// The generated fake has no reaction for a delete-collection action and
	// silently reports success, so the test teaches it the API server's semantics
	// (delete every object matching the selector). The reactor goes through the
	// tracker rather than the typed client: a fake client method called from
	// inside a reactor would re-enter the fake's own lock.
	gvr := corev1.SchemeGroupVersion.WithResource("persistentvolumeclaims")
	// The tracker takes the item kind and derives the list type itself.
	gvk := corev1.SchemeGroupVersion.WithKind("PersistentVolumeClaim")
	tracker := client.Tracker()
	client.PrependReactor("delete-collection", "persistentvolumeclaims", func(action k8stesting.Action) (bool, runtime.Object, error) {
		collection, ok := action.(k8stesting.DeleteCollectionAction)
		if !ok {
			return false, nil, nil
		}
		listed, err := tracker.List(gvr, gvk, collection.GetNamespace())
		if err != nil {
			return true, nil, err
		}
		// The tracker's List ignores list options, so the label match that a real
		// API server performs is done here.
		selector := collection.GetListRestrictions().Labels
		for _, item := range listed.(*corev1.PersistentVolumeClaimList).Items {
			if selector != nil && !selector.Matches(labels.Set(item.Labels)) {
				continue
			}
			if err := tracker.Delete(gvr, item.Namespace, item.Name); err != nil {
				return true, nil, err
			}
		}
		return true, nil, nil
	})
	driver := &KubernetesDriver{namespace: "ns", client: client}

	remaining := func() []string {
		list, err := client.CoreV1().PersistentVolumeClaims("ns").List(ctx, metav1.ListOptions{})
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		names := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			names = append(names, item.Name)
		}
		return names
	}

	if err := driver.Remove(ctx, "weather", RemoveOptions{}); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if names := remaining(); len(names) != 3 {
		t.Fatalf("a plain remove deleted storage: %v", names)
	}

	if err := driver.Remove(ctx, "weather", RemoveOptions{PurgeStorage: true}); err != nil {
		t.Fatalf("Remove(purge) error = %v", err)
	}
	names := remaining()
	if !reflect.DeepEqual(names, []string{"mcp-report-data"}) {
		t.Fatalf("remaining claims = %v, want only the other instance's", names)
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

func (d *forgetRetryDriver) Remove(ctx context.Context, id string, options RemoveOptions) error {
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
		dmFakeDriver: &dmFakeDriver{deployResult: DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}},
		failuresLeft: 1,
		failure:      purgeFailure,
	}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
	if _, err := manager.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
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
			deployResult: DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"},
			removeErr:    errors.New("container engine unavailable"),
		}
		other := newDMTestManager(t, dmSingleEndpointCatalog(), failing)
		if _, err := other.Deploy(ctx, DeployOptions{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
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
