package runtime

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/moby/moby/api/types/container"
)

// TestDockerContainerName pins the deterministic container name: every MCP
// container must carry the `mcp-` prefix so `docker ps -f name=mcp-` finds it.
func TestDockerContainerName(t *testing.T) {
	cases := map[string]string{
		"abc":        "mcp-abc",
		"mcp-1":      "mcp-mcp-1",
		"repo/mcp-2": "mcp-repo/mcp-2",
	}
	for id, want := range cases {
		if got := dockerContainerName(id); got != want {
			t.Errorf("dockerContainerName(%q) = %q, want %q", id, got, want)
		}
	}
}

// TestDockerResourceLimits pins the Engine limit construction, including the
// "unset" encodings the JSON contract uses (omitempty).
//
// 旧测试断言的是 `--cpus/--memory` 旗标；CLI 被删除后，同样的字符串在
// dockerResourceLimits 里被解析成 NanoCPUs 与字节数，因此这里的期望值改为
// container.Resources（2 CPU = 2e9 NanoCPUs，"512m" = 512 MiB）。
func TestDockerResourceLimits(t *testing.T) {
	cases := []struct {
		name      string
		resources *contracts.McpDockerResources
		want      container.Resources
		wantError bool
	}{
		{name: "nil resources are unset", resources: nil},
		{
			name:      "unset fields are unset",
			resources: &contracts.McpDockerResources{},
		},
		{
			name:      "cpu count",
			resources: &contracts.McpDockerResources{CPUs: 2},
			want:      container.Resources{NanoCPUs: 2_000_000_000},
		},
		{
			name:      "fractional cpu",
			resources: &contracts.McpDockerResources{CPUs: 1.5},
			want:      container.Resources{NanoCPUs: 1_500_000_000},
		},
		{
			name:      "memory megabytes",
			resources: &contracts.McpDockerResources{Memory: "512m"},
			want:      container.Resources{Memory: 512 * 1024 * 1024},
		},
		{
			name:      "cpu and memory together",
			resources: &contracts.McpDockerResources{CPUs: 4, Memory: "2g"},
			want:      container.Resources{NanoCPUs: 4_000_000_000, Memory: 2 * 1024 * 1024 * 1024},
		},
		{
			name:      "negative cpu is rejected",
			resources: &contracts.McpDockerResources{CPUs: -1},
			wantError: true,
		},
		{
			name:      "unparseable memory is rejected",
			resources: &contracts.McpDockerResources{Memory: "512 megabytes"},
			wantError: true,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := dockerResourceLimits(testCase.resources)
			if testCase.wantError {
				if err == nil {
					t.Fatalf("dockerResourceLimits(%+v) = %+v, want an error", testCase.resources, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("dockerResourceLimits(%+v) error = %v", testCase.resources, err)
			}
			if !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("dockerResourceLimits(%+v) = %+v, want %+v", testCase.resources, got, testCase.want)
			}
		})
	}
}

// TestDockerVolumeBinds pins two properties at once: the per-instance volume
// name that stops two MCPs from sharing storage, and that a mount path is read
// through the accessor so both declaration forms mount the same place.
//
// dockerVolumeArgs 返回的是 `--volume` 旗标对，CLI 被删除后已不存在；现在由
// dockerVolumeBinds 直接产出 Engine 的绑定字符串（"name:path"），覆盖的仍然是
// 前缀、顺序和挂载路径三件事。
func TestDockerVolumeBinds(t *testing.T) {
	cases := []struct {
		name    string
		id      string
		volumes map[string]contracts.McpVolumeSpec
		want    []string
	}{
		{
			name:    "no volumes emit nothing",
			id:      "weather",
			volumes: nil,
			want:    nil,
		},
		{
			name:    "legacy bare path",
			id:      "weather",
			volumes: map[string]contracts.McpVolumeSpec{"data": contracts.NewVolumeSpec("/var/lib/mcp")},
			want:    []string{"mcp-weather-data-3a6eb079:/var/lib/mcp"},
		},
		{
			name: "sized object mounts its path",
			id:   "report",
			volumes: map[string]contracts.McpVolumeSpec{
				"cache": contracts.NewVolumeSpec("/cache"),
				"data":  {Path: "/data", Size: "10Gi"},
			},
			want: []string{"mcp-report-cache-5e1ecee0:/cache", "mcp-report-data-3a6eb079:/data"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := dockerVolumeBinds(testCase.id, testCase.volumes)
			if len(got) == 0 && len(testCase.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("dockerVolumeBinds() = %#v, want %#v", got, testCase.want)
			}
		})
	}

	// The regression this fixes: two MCPs that both declare `data` used to mount
	// the same docker volume, so one instance read and wrote the other's storage.
	a := dockerVolumeBinds("a", map[string]contracts.McpVolumeSpec{"data": contracts.NewVolumeSpec("/data")})
	b := dockerVolumeBinds("b", map[string]contracts.McpVolumeSpec{"data": contracts.NewVolumeSpec("/data")})
	if reflect.DeepEqual(a, b) {
		t.Fatalf("two MCPs share a volume: %#v", a)
	}
}

// TestVolumeNamesAreInjective pins the data-loss regression: `mcp-<id>-<volume>`
// is ambiguous because both components may contain `-`, so ("a", "b-c") and
// ("a-b", "c") used to compose one name and share one storage volume. The two
// drivers must agree on the composition and it must be deterministic.
func TestVolumeNamesAreInjective(t *testing.T) {
	split := dockerVolumeName("a", "b-c")
	shifted := dockerVolumeName("a-b", "c")
	if split == shifted {
		t.Fatalf("ambiguous composition: both %q and %q render %q", "a/b-c", "a-b/c", split)
	}
	if repeat := dockerVolumeName("a", "b-c"); repeat != split {
		t.Fatalf("dockerVolumeName is not deterministic: %q then %q", split, repeat)
	}
	if claim := k8sVolumeClaimName("a", "b-c"); claim != split {
		t.Fatalf("k8s claim name = %q, want the same composition as docker %q", claim, split)
	}
	if shiftedClaim := k8sVolumeClaimName("a-b", "c"); shiftedClaim == split {
		t.Fatalf("k8s claim names are not injective: both render %q", shiftedClaim)
	}
	// The suffix is 8 lowercase hex digits of sha256(volumeName).
	for _, testCase := range []struct{ id, volume string }{{"a", "b-c"}, {"a-b", "c"}, {"weather", "data"}} {
		name := dockerVolumeName(testCase.id, testCase.volume)
		suffix := name[strings.LastIndex(name, "-")+1:]
		if len(suffix) != 8 || !isLowerHex(suffix) {
			t.Fatalf("dockerVolumeName(%q, %q) = %q, want an 8-digit lowercase hex suffix", testCase.id, testCase.volume, name)
		}
	}
}

// isLowerHex reports whether every byte is 0-9a-f.
func isLowerHex(value string) bool {
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}
