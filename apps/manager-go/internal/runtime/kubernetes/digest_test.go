package kubernetes

import (
	"errors"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/runtime"
	"github.com/mcp-platform/manager/internal/testfixture"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func digestPod(name, imageID string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "test", Labels: map[string]string{instanceLabel: "weather"}, Annotations: map[string]string{configRevisionAnnotation: "revision"}},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "mcp", Image: "registry.local/weather:v1"}}},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: "mcp", Ready: true, ImageID: imageID}}},
	}
}

func TestKubernetesDigestRequiresConsistentManifestIdentities(t *testing.T) {
	a, b := testfixture.Digest("a"), testfixture.Digest("b")
	input := runtime.DeployInput{ID: "weather", Image: "registry.local/weather:v1", ConfigRevision: "revision", Runtime: contracts.McpRuntimeSpec{Port: 8080}}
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
			driver := &Driver{}
			if got := driver.deployedImageDigest(t.Context(), client, "test", input); got != tc.want {
				t.Fatalf("digest = %q, want %q", got, tc.want)
			}
		})
	}
	// A manifest-list pin is already authoritative, even when platform manifests
	// differ or there are zero replicas. It must never be replaced by one platform.
	input.Image = "registry.local/weather@" + a
	driver := &Driver{}
	if got := driver.deployedImageDigest(t.Context(), fake.NewClientset(), "test", input); got != a {
		t.Fatalf("manifest-list pin = %s", got)
	}
}

func TestKubernetesDigestIgnoresSupersededAndTerminatingPods(t *testing.T) {
	a, b := testfixture.Digest("a"), testfixture.Digest("b")
	current := digestPod("current", "registry.local/weather@"+a)
	old := digestPod("old", "registry.local/weather@"+b)
	old.Annotations[configRevisionAnnotation] = "old-revision"
	terminating := digestPod("terminating", "registry.local/weather@"+b)
	now := metav1.Now()
	terminating.DeletionTimestamp = &now
	client := fake.NewClientset(current, old, terminating)
	driver := &Driver{}
	input := runtime.DeployInput{ID: "weather", Image: "registry.local/weather:v1", ConfigRevision: "revision"}
	if got := driver.deployedImageDigest(t.Context(), client, "test", input); got != a {
		t.Fatalf("digest = %s, want current manifest %s", got, a)
	}
}

func TestKubernetesResumeRecognizesSameManifestBehindTag(t *testing.T) {
	for _, same := range []bool{true, false} {
		t.Run(map[bool]string{true: "same manifest", false: "different manifest"}[same], func(t *testing.T) {
			actual := testfixture.Digest("a")
			if !same {
				actual = testfixture.Digest("b")
			}
			deployment := completeKubernetesDeployment()
			deployment.Spec.Template.Spec.Containers[0].Image = "registry.local/weather:v1"
			deployment.Spec.Template.Spec.Containers = append([]corev1.Container{{Name: "injected-proxy", Image: "proxy:v1"}}, deployment.Spec.Template.Spec.Containers...)
			client := fake.NewClientset(deployment, digestPod("pod-a", "registry.local/weather@"+actual), digestPod("pod-b", "registry.local/weather@"+actual))
			replacement := errors.New("replacement required")
			client.PrependReactor("update", "deployments", func(k8stesting.Action) (bool, k8sruntime.Object, error) { return true, nil, replacement })
			driver := &Driver{namespace: "test", client: client}
			result, err := driver.Deploy(t.Context(), runtime.DeployInput{ID: "weather", Image: "registry.local/weather@" + testfixture.Digest("a"), ConfigRevision: "revision", Resume: true, Runtime: contracts.McpRuntimeSpec{Port: 8080}})
			if same {
				if err != nil || result.Digest != testfixture.Digest("a") {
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
