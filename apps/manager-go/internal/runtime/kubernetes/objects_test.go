package kubernetes

import (
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/runtime"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

// TestKubernetesPodVolumeNamesAreDNSLabels pins the second half of the volume
// naming fix: the Pod volume name is a generated `v0`, `v1`, … in sorted
// declaration order — never the manifest volume key, which may contain a dot or
// exceed the 63-character DNS-1123 label limit (and the claim name, a
// subdomain, may do both).
func TestKubernetesPodVolumeNamesAreDNSLabels(t *testing.T) {
	longKey := strings.Repeat("long-volume-key-", 6) + "end" // 99 characters: over the 63-char label limit
	driver := &Driver{imagePullPolicy: corev1.PullIfNotPresent, pvcStorage: "1Gi"}
	objects, err := driver.buildObjects(runtime.DeployInput{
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
		runtime.VolumeName("weather", "cache"),
		runtime.VolumeName("weather", "data.v1"),
		runtime.VolumeName("weather", longKey),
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
			driver := &Driver{imagePullPolicy: corev1.PullIfNotPresent, pvcStorage: testCase.pvcStorage}
			objects, err := driver.buildObjects(runtime.DeployInput{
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
			dataClaim := runtime.VolumeName("weather", "data")
			cacheClaim := runtime.VolumeName("weather", "cache")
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
