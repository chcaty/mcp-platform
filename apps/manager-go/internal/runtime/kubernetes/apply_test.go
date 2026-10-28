package kubernetes

import (
	"errors"
	"reflect"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/runtime"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func kubernetesApplyFixture(t *testing.T, image string) *k8sObjects {
	t.Helper()
	driver := &Driver{
		imagePullPolicy: corev1.PullIfNotPresent,
		pvcStorage:      "1Gi",
	}
	objects, err := driver.buildObjects(runtime.DeployInput{
		ID:    "test",
		Image: image,
		Runtime: contracts.McpRuntimeSpec{
			Port: 8080,
			Docker: &contracts.McpDockerRuntime{
				Volumes: map[string]contracts.McpVolumeSpec{"data": contracts.NewVolumeSpec("/data")},
			},
			Autoscaling: &contracts.McpAutoscalingSpec{
				Enabled: true, MinReplicas: 1, MaxReplicas: 3,
				TargetActiveTasksPerReplica: 5,
			},
		},
	}, "test-namespace")
	if err != nil {
		t.Fatal(err)
	}
	return objects
}

// Re-applying a deployment must carry the API server's immutable Service
// allocation and the resource versions used for optimistic concurrency.
func TestKubernetesApplyPreservesLiveMetadata(t *testing.T) {
	ctx := t.Context()
	live := kubernetesApplyFixture(t, "image:old")
	live.deployment.ResourceVersion = "deployment-version"
	live.hpa.ResourceVersion = "hpa-version"
	live.pvcs[0].ResourceVersion = "pvc-version"
	live.service.ResourceVersion = "service-version"
	live.service.Spec.ClusterIP = "10.0.0.10"
	live.service.Spec.ClusterIPs = []string{"10.0.0.10", "fd00::10"}
	live.service.Spec.IPFamilies = []corev1.IPFamily{corev1.IPv4Protocol, corev1.IPv6Protocol}
	familyPolicy := corev1.IPFamilyPolicyPreferDualStack
	live.service.Spec.IPFamilyPolicy = &familyPolicy
	client := fake.NewClientset(live.deployment, live.service, live.hpa, live.pvcs[0])

	for _, image := range []string{"image:new", "image:new"} {
		desired := kubernetesApplyFixture(t, image)
		if err := applyObjects(ctx, client, desired); err != nil {
			t.Fatal(err)
		}
		deployment, err := client.AppsV1().Deployments(live.namespace).Get(ctx, live.deployment.Name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if deployment.ResourceVersion != live.deployment.ResourceVersion || deployment.Spec.Template.Spec.Containers[0].Image != image {
			t.Fatalf("deployment did not retain version or apply image: %+v", deployment)
		}
		service, err := client.CoreV1().Services(live.namespace).Get(ctx, live.service.Name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if service.ResourceVersion != live.service.ResourceVersion ||
			service.Spec.ClusterIP != live.service.Spec.ClusterIP ||
			!reflect.DeepEqual(service.Spec.ClusterIPs, live.service.Spec.ClusterIPs) ||
			!reflect.DeepEqual(service.Spec.IPFamilies, live.service.Spec.IPFamilies) ||
			!reflect.DeepEqual(service.Spec.IPFamilyPolicy, live.service.Spec.IPFamilyPolicy) {
			t.Fatalf("service allocation changed: %+v", service.Spec)
		}
		hpa, err := client.AutoscalingV2().HorizontalPodAutoscalers(live.namespace).Get(ctx, live.hpa.Name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if hpa.ResourceVersion != live.hpa.ResourceVersion {
			t.Fatalf("HPA version = %q", hpa.ResourceVersion)
		}
		claim, err := client.CoreV1().PersistentVolumeClaims(live.namespace).Get(ctx, live.pvcs[0].Name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if claim.ResourceVersion != live.pvcs[0].ResourceVersion {
			t.Fatalf("PVC version = %q", claim.ResourceVersion)
		}
	}
	for _, action := range client.Actions() {
		if action.GetVerb() == "create" || action.GetVerb() == "delete" {
			t.Fatalf("re-apply recreated an existing resource: %s %s", action.GetVerb(), action.GetResource().Resource)
		}
	}
}

func TestKubernetesApplyPropagatesReadFailure(t *testing.T) {
	for _, resource := range []string{"persistentvolumeclaims", "deployments", "horizontalpodautoscalers", "services"} {
		t.Run(resource, func(t *testing.T) {
			cause := errors.New("API unavailable")
			client := fake.NewClientset()
			client.PrependReactor("get", resource, func(k8stesting.Action) (bool, k8sruntime.Object, error) {
				return true, nil, cause
			})
			if err := applyObjects(t.Context(), client, kubernetesApplyFixture(t, "image:new")); !errors.Is(err, cause) {
				t.Fatalf("apply error = %v, want underlying API failure", err)
			}
			for _, action := range client.Actions() {
				if action.GetResource().Resource == resource && action.GetVerb() != "get" {
					t.Fatalf("wrote resource after read failure: %s", action.GetVerb())
				}
			}
		})
	}
}

func TestKubernetesApplyPreservesLargerBoundVolumeDuringRollback(t *testing.T) {
	for _, desiredSize := range []string{"1Gi", "8Gi"} {
		t.Run(desiredSize, func(t *testing.T) {
			live := kubernetesApplyFixture(t, "image:new")
			live.pvcs[0].Spec.VolumeName = "persistent-data-volume"
			live.pvcs[0].Spec.Resources.Requests[corev1.ResourceStorage] = resource.MustParse("5Gi")
			client := fake.NewClientset(live.deployment, live.service, live.hpa, live.pvcs[0])
			desired := kubernetesApplyFixture(t, "image:old")
			desired.pvcs[0].Spec.Resources.Requests[corev1.ResourceStorage] = resource.MustParse(desiredSize)
			if err := applyObjects(t.Context(), client, desired); err != nil {
				t.Fatal(err)
			}
			actual, err := client.CoreV1().PersistentVolumeClaims(live.namespace).Get(t.Context(), live.pvcs[0].Name, metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			expected := desiredSize
			if desiredSize == "1Gi" {
				expected = "5Gi"
			}
			size := actual.Spec.Resources.Requests[corev1.ResourceStorage]
			if size.Cmp(resource.MustParse(expected)) != 0 || actual.Spec.VolumeName != "persistent-data-volume" {
				t.Fatalf("lost PVC allocation: %+v", actual.Spec)
			}
		})
	}
}
