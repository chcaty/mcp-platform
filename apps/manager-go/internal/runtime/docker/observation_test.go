package docker

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/runtime"
	"github.com/mcp-platform/manager/internal/testfixture"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	mobyclient "github.com/moby/moby/client"
)

// TestDockerStatusReportsAMissingContainer pins the not-found classification on
// the inspect path. 旧测试用 stderr 文本表达"没有这个容器"；现在 Engine 返回的是
// errdefs 哨兵，fakeDocker 注入的正是它，所以这里走的是驱动真实的 IsNotFound 分支。
func TestDockerStatusReportsAMissingContainer(t *testing.T) {
	fake := &fakeDocker{containerInspect: func(context.Context, string, mobyclient.ContainerInspectOptions) (mobyclient.ContainerInspectResult, error) {
		return mobyclient.ContainerInspectResult{}, cerrdefs.ErrNotFound
	}}
	driver, err := New(Options{Client: fake})
	if err != nil {
		t.Fatalf("NewDockerDriver: %v", err)
	}
	status, err := driver.Status(context.Background(), "weather")
	if err != nil {
		t.Fatalf("Status() error = %v, want nil for a missing container", err)
	}
	if status != runtime.StatusMissing {
		t.Fatalf("Status() = %q, want %q", status, runtime.StatusMissing)
	}
	if !slices.Equal(fake.inspectedContainers, []string{"mcp-weather"}) {
		t.Fatalf("inspected containers = %v, want [mcp-weather]", fake.inspectedContainers)
	}
}

func TestDockerObserveRestoresIdentityFromOneInspect(t *testing.T) {
	info := container.InspectResponse{ID: "0123456789abcdef", State: &container.State{Status: container.StateRunning, Running: true}, NetworkSettings: &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{"mcp": {IPAddress: netip.MustParseAddr("10.0.0.4")}}}}
	info.Config = &container.Config{Image: "registry.local/weather:v1", Labels: map[string]string{"mcp-platform.config-revision": "revision-v1"}}
	var failure error
	fake := &fakeDocker{containerInspect: func(context.Context, string, mobyclient.ContainerInspectOptions) (mobyclient.ContainerInspectResult, error) {
		return mobyclient.ContainerInspectResult{Container: info}, failure
	}}
	driver := &Driver{client: fake, probe: func(context.Context, string, time.Duration) bool { return true }}
	observed, err := driver.Observe(t.Context(), "weather", contracts.McpRuntimeSpec{Port: 8080, McpPath: "/custom"})
	if err != nil || observed.Status != runtime.StatusHealthy || observed.ContainerID != info.ID || observed.InternalURL != "http://10.0.0.4:8080/custom" || len(observed.Pods) != 1 || observed.Pods[0].PodID != "0123456789ab" {
		t.Fatalf("observation = %+v, %v", observed, err)
	}
	if observed.Image != info.Config.Image || observed.ConfigRevision != "revision-v1" {
		t.Fatalf("observed runtime identity = %+v", observed)
	}
	if len(fake.inspectedContainers) != 1 {
		t.Fatal("status/address/pods came from separate inspections")
	}
	failure = errors.New("engine unavailable")
	if _, err := driver.Observe(t.Context(), "weather", contracts.McpRuntimeSpec{Port: 8080}); !errors.Is(err, failure) {
		t.Fatalf("unknown = %v", err)
	}
	if status, err := driver.Status(t.Context(), "weather"); !errors.Is(err, failure) || status == runtime.StatusMissing {
		t.Fatalf("failed inspection classified missing: %s, %v", status, err)
	}
	failure = cerrdefs.ErrNotFound
	if observation, err := driver.Observe(t.Context(), "weather", contracts.McpRuntimeSpec{Port: 8080}); err != nil || observation.Status != runtime.StatusMissing {
		t.Fatalf("missing = %+v, %v", observation, err)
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
	dataVolume := runtime.VolumeName("weather", "data")
	cacheVolume := runtime.VolumeName("weather", "cache")
	cases := []struct {
		name         string
		options      runtime.RemoveOptions
		volumeError  error
		wantVolumes  []string
		wantError    bool
		wantErrorNum int
	}{
		{
			name:    "default keeps the volumes",
			options: runtime.RemoveOptions{Volumes: []string{"data"}},
		},
		{
			name:        "purge removes the composed names only",
			options:     runtime.RemoveOptions{PurgeStorage: true, Volumes: []string{"data", "cache"}},
			wantVolumes: []string{dataVolume, cacheVolume},
		},
		{
			name:        "a volume that is already gone is not a failure",
			options:     runtime.RemoveOptions{PurgeStorage: true, Volumes: []string{"data"}},
			volumeError: cerrdefs.ErrNotFound,
			wantVolumes: []string{dataVolume},
		},
		{
			name:         "any other volume failure is reported",
			options:      runtime.RemoveOptions{PurgeStorage: true, Volumes: []string{"data"}},
			volumeError:  volumeFailure,
			wantVolumes:  []string{dataVolume},
			wantError:    true,
			wantErrorNum: 1,
		},
		{
			// errors.Join：多个卷同时失败时每个失败都要出现在错误里，不能被最后一个
			// 覆盖掉。
			name:         "every failing volume is joined into one error",
			options:      runtime.RemoveOptions{PurgeStorage: true, Volumes: []string{"data", "cache"}},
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
			driver, err := New(Options{Client: fake})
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
				if !strings.HasPrefix(name, "mcp-weather-") || !testfixture.IsLowerHex(name[strings.LastIndex(name, "-")+1:]) {
					t.Fatalf("purge targeted a name the create path did not compose: %q", name)
				}
			}
		})
	}
}
