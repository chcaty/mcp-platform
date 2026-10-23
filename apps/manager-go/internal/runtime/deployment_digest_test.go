package runtime

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
	mobyclient "github.com/moby/moby/client"
	digest "github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestImageDigestReferences(t *testing.T) {
	d := revisionDigest("a")
	if got := imageWithDigest("registry.local:5000/team/weather:v1", d); got != "registry.local:5000/team/weather@"+d {
		t.Fatalf("pinned image = %s", got)
	}
	if got := imageWithDigest("registry.local/weather:v1", "sha256:invalid"); got != "registry.local/weather:v1" {
		t.Fatalf("invalid digest was used: %s", got)
	}
	for _, tc := range []struct {
		id   string
		want string
	}{
		{"docker-pullable://registry.local/weather@" + d, d},
		{"registry.local/weather@" + d, d},
		{"docker://" + d, ""},
		{d, ""},
		{"registry.local/other@" + d, ""},
		{"registry.local/weather:v1", ""},
	} {
		if got := registryImageDigest(tc.id, "registry.local/weather:v1"); got != tc.want {
			t.Errorf("digest(%s) = %q, want %q", tc.id, got, tc.want)
		}
	}
}

func TestDockerDigestUsesActualManifestNotConfigID(t *testing.T) {
	a, b := revisionDigest("a"), revisionDigest("b")
	for _, tc := range []struct {
		name       string
		descriptor string
		refs       []string
		want       string
	}{
		{"manifest descriptor", a, nil, a},
		{"matching repo digest", "", []string{"registry.local/weather@" + a, "registry.local/other@" + b}, a},
		{"ambiguous repo digests", "", []string{"registry.local/weather@" + a, "registry.local/weather@" + b}, ""},
		{"only config ID", "", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := container.InspectResponse{ID: "actual-container", Image: b}
			if tc.descriptor != "" {
				info.ImageManifestDescriptor = &ocispec.Descriptor{Digest: digest.Digest(tc.descriptor)}
			}
			f := &fakeDocker{
				containerInspect: func(context.Context, string, mobyclient.ContainerInspectOptions) (mobyclient.ContainerInspectResult, error) {
					return mobyclient.ContainerInspectResult{Container: info}, nil
				},
				imageInspect: func(_ context.Context, ref string, _ ...mobyclient.ImageInspectOption) (mobyclient.ImageInspectResult, error) {
					if ref != b {
						t.Fatalf("inspected mutable tag %s", ref)
					}
					return mobyclient.ImageInspectResult{InspectResponse: image.InspectResponse{ID: b, RepoDigests: tc.refs}}, nil
				},
			}
			driver := &DockerDriver{client: f}
			if got := driver.deployedImageDigest(t.Context(), "mcp-weather", "registry.local/weather:v1"); got != tc.want {
				t.Fatalf("digest = %s, want %s", got, tc.want)
			}
		})
	}
}

func digestPod(name, imageID string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "test", Labels: map[string]string{instanceLabel: "weather"}, Annotations: map[string]string{configRevisionAnnotation: "revision"}},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "mcp", Image: "registry.local/weather:v1"}}},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: "mcp", Ready: true, ImageID: imageID}}},
	}
}

func TestKubernetesDigestRequiresConsistentManifestIdentities(t *testing.T) {
	a, b := revisionDigest("a"), revisionDigest("b")
	input := DeployInput{ID: "weather", Image: "registry.local/weather:v1", ConfigRevision: "revision", Runtime: contracts.McpRuntimeSpec{Port: 8080}}
	for _, tc := range []struct {
		name          string
		first, second string
		want          string
	}{
		{"same manifest", "registry.local/weather@" + a, "docker-pullable://registry.local/weather@" + a, a},
		{"mixed platform manifests", "registry.local/weather@" + a, "registry.local/weather@" + b, ""},
		{"unknown second identity", "registry.local/weather@" + a, "containerd://" + b, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewClientset(digestPod("pod-a", tc.first), digestPod("pod-b", tc.second))
			driver := &KubernetesDriver{}
			if got := driver.deployedImageDigest(t.Context(), client, "test", input); got != tc.want {
				t.Fatalf("digest = %q, want %q", got, tc.want)
			}
		})
	}
	// A manifest-list pin is already authoritative, even when platform manifests
	// differ or there are zero replicas. It must never be replaced by one platform.
	input.Image = "registry.local/weather@" + a
	driver := &KubernetesDriver{}
	if got := driver.deployedImageDigest(t.Context(), fake.NewClientset(), "test", input); got != a {
		t.Fatalf("manifest-list pin = %s", got)
	}
}

func TestKubernetesDigestIgnoresSupersededAndTerminatingPods(t *testing.T) {
	a, b := revisionDigest("a"), revisionDigest("b")
	current := digestPod("current", "registry.local/weather@"+a)
	old := digestPod("old", "registry.local/weather@"+b)
	old.Annotations[configRevisionAnnotation] = "old-revision"
	terminating := digestPod("terminating", "registry.local/weather@"+b)
	now := metav1.Now()
	terminating.DeletionTimestamp = &now
	client := fake.NewClientset(current, old, terminating)
	driver := &KubernetesDriver{}
	input := DeployInput{ID: "weather", Image: "registry.local/weather:v1", ConfigRevision: "revision"}
	if got := driver.deployedImageDigest(t.Context(), client, "test", input); got != a {
		t.Fatalf("digest = %s, want current manifest %s", got, a)
	}
}

func TestDockerResumeRecognizesSameManifestBehindTag(t *testing.T) {
	for _, same := range []bool{true, false} {
		t.Run(map[bool]string{true: "same manifest", false: "different manifest"}[same], func(t *testing.T) {
			actual := revisionDigest("a")
			if !same {
				actual = revisionDigest("b")
			}
			replacement := errors.New("replacement required")
			info := container.InspectResponse{
				ID: "existing-container", Config: &container.Config{Image: "registry.local/weather:v1", Labels: map[string]string{"mcp-platform.config-revision": "revision"}},
				State: &container.State{Running: true, Status: container.StateRunning}, ImageManifestDescriptor: &ocispec.Descriptor{Digest: digest.Digest(actual)},
				NetworkSettings: &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{"mcp": {IPAddress: netip.MustParseAddr("10.0.0.4")}}},
			}
			f := &fakeDocker{
				containerInspect: func(context.Context, string, mobyclient.ContainerInspectOptions) (mobyclient.ContainerInspectResult, error) {
					return mobyclient.ContainerInspectResult{Container: info}, nil
				},
				containerCreate: func(context.Context, mobyclient.ContainerCreateOptions) (mobyclient.ContainerCreateResult, error) {
					return mobyclient.ContainerCreateResult{}, replacement
				},
			}
			driver := &DockerDriver{client: f, healthTimeout: time.Second, probe: func(context.Context, string, time.Duration) bool { return true }}
			result, err := driver.Deploy(t.Context(), DeployInput{ID: "weather", Image: "registry.local/weather@" + revisionDigest("a"), ConfigRevision: "revision", Resume: true, Runtime: contracts.McpRuntimeSpec{Port: 8080}})
			if same {
				if err != nil || result.ContainerID != info.ID || len(f.removedContainers) != 0 || len(f.createdContainers) != 0 {
					t.Fatalf("same manifest restarted: %+v, %v; removals %v", result, err, f.removedContainers)
				}
			} else if !errors.Is(err, replacement) {
				t.Fatalf("different manifest was reused: %+v, %v", result, err)
			}
		})
	}
}

func TestDockerResumeKnownInstanceWithLegacyConfigLabel(t *testing.T) {
	info := container.InspectResponse{
		ID:              "known-container",
		Config:          &container.Config{Image: "registry.local/weather:v1", Labels: map[string]string{"mcp-platform.config-revision": "legacy-revision"}},
		State:           &container.State{Running: true, Status: container.StateRunning},
		NetworkSettings: &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{"mcp": {IPAddress: netip.MustParseAddr("10.0.0.4")}}},
	}
	f := &fakeDocker{containerInspect: func(context.Context, string, mobyclient.ContainerInspectOptions) (mobyclient.ContainerInspectResult, error) {
		return mobyclient.ContainerInspectResult{Container: info}, nil
	}}
	driver := &DockerDriver{client: f, healthTimeout: time.Second, probe: func(context.Context, string, time.Duration) bool { return true }}
	result, err := driver.Deploy(t.Context(), DeployInput{ID: "weather", Image: info.Config.Image, ConfigRevision: "new-revision", Resume: true,
		ResumeContainerID: info.ID, Runtime: contracts.McpRuntimeSpec{Port: 8080}})
	if err != nil || result.ContainerID != info.ID || len(f.removedContainers) != 0 {
		t.Fatalf("known container was replaced: %+v, %v; removals %v", result, err, f.removedContainers)
	}
}

func TestDockerResumeInspectFailureDoesNotReplaceContainer(t *testing.T) {
	failure := errors.New("Docker API unavailable")
	f := &fakeDocker{containerInspect: func(context.Context, string, mobyclient.ContainerInspectOptions) (mobyclient.ContainerInspectResult, error) {
		return mobyclient.ContainerInspectResult{}, failure
	}}
	driver := &DockerDriver{client: f}
	_, err := driver.Deploy(t.Context(), DeployInput{ID: "weather", Image: "registry.local/weather:v1", Resume: true})
	if !errors.Is(err, failure) || len(f.removedContainers) != 0 {
		t.Fatalf("inspect failure removed container: %v; removals %v", err, f.removedContainers)
	}
}

func TestKubernetesResumeRecognizesSameManifestBehindTag(t *testing.T) {
	for _, same := range []bool{true, false} {
		t.Run(map[bool]string{true: "same manifest", false: "different manifest"}[same], func(t *testing.T) {
			actual := revisionDigest("a")
			if !same {
				actual = revisionDigest("b")
			}
			deployment := completeKubernetesDeployment()
			deployment.Spec.Template.Spec.Containers[0].Image = "registry.local/weather:v1"
			deployment.Spec.Template.Spec.Containers = append([]corev1.Container{{Name: "injected-proxy", Image: "proxy:v1"}}, deployment.Spec.Template.Spec.Containers...)
			client := fake.NewClientset(deployment, digestPod("pod-a", "registry.local/weather@"+actual), digestPod("pod-b", "registry.local/weather@"+actual))
			replacement := errors.New("replacement required")
			client.PrependReactor("update", "deployments", func(k8stesting.Action) (bool, k8sruntime.Object, error) { return true, nil, replacement })
			driver := &KubernetesDriver{namespace: "test", client: client}
			result, err := driver.Deploy(t.Context(), DeployInput{ID: "weather", Image: "registry.local/weather@" + revisionDigest("a"), ConfigRevision: "revision", Resume: true, Runtime: contracts.McpRuntimeSpec{Port: 8080}})
			if same {
				if err != nil || result.Digest != revisionDigest("a") {
					t.Fatalf("same manifest = %+v, %v", result, err)
				}
				for _, action := range client.Actions() {
					if action.GetVerb() != "get" && action.GetVerb() != "list" {
						t.Fatalf("same manifest mutated: %s", action.GetVerb())
					}
				}
			} else if !errors.Is(err, replacement) {
				t.Fatalf("different manifest was reused: %+v, %v", result, err)
			}
		})
	}
}
