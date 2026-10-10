package runtime

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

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

// TestKubernetesPodVolumeNamesAreDNSLabels pins the second half of the volume
// naming fix: the Pod volume name is a generated `v0`, `v1`, … in sorted
// declaration order — never the manifest volume key, which may contain a dot or
// exceed the 63-character DNS-1123 label limit (and the claim name, a
// subdomain, may do both).
func TestKubernetesPodVolumeNamesAreDNSLabels(t *testing.T) {
	longKey := strings.Repeat("long-volume-key-", 6) + "end" // 99 characters: over the 63-char label limit
	driver := &KubernetesDriver{imagePullPolicy: corev1.PullIfNotPresent, pvcStorage: "1Gi"}
	objects, err := driver.buildObjects(DeployInput{
		ID:    "weather",
		Image: "image:1",
		Runtime: contracts.McpRuntimeSpec{
			Port: 8080,
			Docker: &contracts.McpDockerRuntime{
				Volumes: map[string]contracts.McpVolumeSpec{
					"data.v1": contracts.NewVolumeSpec("/dotted"),
					longKey:   contracts.NewVolumeSpec("/long"),
					"cache":   contracts.NewVolumeSpec("/cache"),
				},
			},
		},
	}, "test-namespace")
	if err != nil {
		t.Fatalf("buildObjects: %v", err)
	}

	// Sorted keys: cache, data.v1, long-volume-key-… → v0, v1, v2.
	wantPodNames := []string{"v0", "v1", "v2"}
	wantClaims := []string{
		k8sVolumeClaimName("weather", "cache"),
		k8sVolumeClaimName("weather", "data.v1"),
		k8sVolumeClaimName("weather", longKey),
	}
	podVolumes := objects.deployment.Spec.Template.Spec.Volumes
	if len(podVolumes) != len(wantPodNames) {
		t.Fatalf("pod volumes = %d, want %d", len(podVolumes), len(wantPodNames))
	}
	for index, volume := range podVolumes {
		if volume.Name != wantPodNames[index] {
			t.Errorf("pod volume %d name = %q, want %q", index, volume.Name, wantPodNames[index])
		}
		if errs := validation.IsDNS1123Label(volume.Name); len(errs) != 0 {
			t.Errorf("pod volume name %q is not a DNS-1123 label: %v", volume.Name, errs)
		}
		if volume.PersistentVolumeClaim == nil || volume.PersistentVolumeClaim.ClaimName != wantClaims[index] {
			t.Errorf("pod volume %d claim = %#v, want %q", index, volume.PersistentVolumeClaim, wantClaims[index])
		}
	}

	// Every mount must name one of the generated pod volumes, and each claim
	// must be mounted exactly once at its declared path.
	wantMountPaths := map[string]string{
		wantClaims[0]: "/cache",
		wantClaims[1]: "/dotted",
		wantClaims[2]: "/long",
	}
	claimByPodVolume := map[string]string{}
	for _, volume := range podVolumes {
		claimByPodVolume[volume.Name] = volume.PersistentVolumeClaim.ClaimName
	}
	mounted := 0
	for _, container := range objects.deployment.Spec.Template.Spec.Containers {
		for _, mount := range container.VolumeMounts {
			claim, ok := claimByPodVolume[mount.Name]
			if !ok {
				t.Fatalf("mount %q does not name a pod volume; pod volumes are %v", mount.Name, claimByPodVolume)
			}
			if want := wantMountPaths[claim]; mount.MountPath != want {
				t.Errorf("mount %q (claim %s) = %q, want %q", mount.Name, claim, mount.MountPath, want)
			}
			mounted++
		}
	}
	if mounted != len(wantPodNames) {
		t.Errorf("volume mounts = %d, want %d", mounted, len(wantPodNames))
	}
}

// TestKubernetesVolumeStorageSize pins the size precedence: a volume's own
// declared size wins, and a volume without one falls back to the platform-wide
// MCP_PVC_STORAGE value and then to the historical 1Gi.
func TestKubernetesVolumeStorageSize(t *testing.T) {
	cases := []struct {
		name       string
		pvcStorage string
		wantData   string
		wantCache  string
	}{
		{name: "platform default backs the unsized volume", pvcStorage: "2Gi", wantData: "10Gi", wantCache: "2Gi"},
		{name: "empty setting is the historical 1Gi", pvcStorage: "", wantData: "10Gi", wantCache: "1Gi"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			driver := &KubernetesDriver{imagePullPolicy: corev1.PullIfNotPresent, pvcStorage: testCase.pvcStorage}
			objects, err := driver.buildObjects(DeployInput{
				ID:    "weather",
				Image: "image:1",
				Runtime: contracts.McpRuntimeSpec{
					Port: 8080,
					Docker: &contracts.McpDockerRuntime{
						Volumes: map[string]contracts.McpVolumeSpec{
							"data":  {Path: "/data", Size: "10Gi"},
							"cache": contracts.NewVolumeSpec("/cache"),
						},
					},
				},
			}, "test-namespace")
			if err != nil {
				t.Fatalf("buildObjects: %v", err)
			}
			storage := map[string]string{}
			for _, claim := range objects.pvcs {
				storage[claim.Name] = claim.Spec.Resources.Requests.Storage().String()
			}
			dataClaim := k8sVolumeClaimName("weather", "data")
			cacheClaim := k8sVolumeClaimName("weather", "cache")
			if got := storage[dataClaim]; got != testCase.wantData {
				t.Errorf("data PVC %s storage = %q, want %q", dataClaim, got, testCase.wantData)
			}
			if got := storage[cacheClaim]; got != testCase.wantCache {
				t.Errorf("cache PVC %s storage = %q, want %q", cacheClaim, got, testCase.wantCache)
			}
			// The Pod volume name is generated; what it must do is point at the
			// composed claim of the volume it was declared for.
			claimByPodVolume := map[string]string{}
			for _, volume := range objects.deployment.Spec.Template.Spec.Volumes {
				if volume.PersistentVolumeClaim != nil {
					claimByPodVolume[volume.Name] = volume.PersistentVolumeClaim.ClaimName
				}
			}
			// Sorted declaration order: cache → v0, data → v1.
			if claimByPodVolume["v0"] != cacheClaim || claimByPodVolume["v1"] != dataClaim {
				t.Errorf("pod volume claims = %v, want v0=%s v1=%s", claimByPodVolume, cacheClaim, dataClaim)
			}
			// The mount paths must survive the per-volume sizing change.
			wantMounts := map[string]string{cacheClaim: "/cache", dataClaim: "/data"}
			mounted := 0
			for _, container := range objects.deployment.Spec.Template.Spec.Containers {
				for _, mount := range container.VolumeMounts {
					claim, ok := claimByPodVolume[mount.Name]
					if !ok {
						t.Fatalf("mount %q does not name a pod volume: %v", mount.Name, claimByPodVolume)
					}
					if want, ok := wantMounts[claim]; ok && mount.MountPath != want {
						t.Errorf("mount %s (claim %s) = %q, want %q", mount.Name, claim, mount.MountPath, want)
					}
					mounted++
				}
			}
			if mounted != 2 {
				t.Errorf("volume mounts = %d, want 2", mounted)
			}
		})
	}
}

// TestApplyDeployVolumeSizeOverride covers the deploy-time override: only the
// volumes the operator named are touched, and a legacy bare-path declaration
// picks the size up through the accessor.
func TestApplyDeployVolumeSizeOverride(t *testing.T) {
	base := contracts.McpRuntimeSpec{
		Port: 8080,
		Docker: &contracts.McpDockerRuntime{
			Volumes: map[string]contracts.McpVolumeSpec{
				"data":  contracts.NewVolumeSpec("/data"),
				"cache": {Path: "/cache", Size: "1Gi"},
			},
		},
	}

	t.Run("no override is a no-op", func(t *testing.T) {
		for _, sizes := range []contracts.DeploymentVolumeSizes{nil, {}} {
			got := applyDeployVolumeSizeOverride(base, sizes)
			if !reflect.DeepEqual(got, base) {
				t.Fatalf("result = %+v, want the input spec", got)
			}
		}
	})

	t.Run("named volumes are overridden and others keep their size", func(t *testing.T) {
		got := applyDeployVolumeSizeOverride(base, contracts.DeploymentVolumeSizes{"data": "20Gi"})
		data := got.Docker.Volumes["data"]
		if data.MountPath() != "/data" || data.StorageSize() != "20Gi" {
			t.Fatalf("data = %+v, want path /data size 20Gi", data)
		}
		if cache := got.Docker.Volumes["cache"]; cache.StorageSize() != "1Gi" {
			t.Fatalf("cache = %+v, want its declared 1Gi kept", cache)
		}
		// The declaration itself must not be mutated: the same spec is reused by
		// later deploys that pass no override.
		if base.Docker.Volumes["data"].StorageSize() != "" {
			t.Fatalf("the input spec was mutated: %+v", base.Docker.Volumes["data"])
		}
	})

	t.Run("undeclared names are ignored", func(t *testing.T) {
		got := applyDeployVolumeSizeOverride(base, contracts.DeploymentVolumeSizes{"absent": "20Gi"})
		if _, present := got.Docker.Volumes["absent"]; present {
			t.Fatalf("an undeclared volume was invented: %+v", got.Docker.Volumes)
		}
		if len(got.Docker.Volumes) != 2 {
			t.Fatalf("volumes = %+v, want the two declared ones", got.Docker.Volumes)
		}
	})

	t.Run("a spec without docker volumes is untouched", func(t *testing.T) {
		plain := contracts.McpRuntimeSpec{Port: 8080}
		if got := applyDeployVolumeSizeOverride(plain, contracts.DeploymentVolumeSizes{"data": "20Gi"}); !reflect.DeepEqual(got, plain) {
			t.Fatalf("result = %+v, want the input spec", got)
		}
	})
}
