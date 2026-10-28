package kubernetes

import (
	"context"

	"github.com/mcp-platform/manager/internal/foundation/imageref"
	"github.com/mcp-platform/manager/internal/runtime"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// An unpinned multi-architecture or mixed-tag rollout may have several digests.
// Do not pretend one Pod's platform manifest identifies the entire revision.
func (d *Driver) deployedImageDigest(ctx context.Context, client kubernetes.Interface, namespace string, input runtime.DeployInput) string {
	if pinned := imageref.PinnedDigest(input.Image); pinned != "" {
		return pinned
	}
	pods, err := client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: instanceLabel + "=" + input.ID})
	if err != nil {
		return ""
	}
	found := ""
	for _, pod := range pods.Items {
		if !pod.DeletionTimestamp.IsZero() || pod.Status.Phase != corev1.PodRunning {
			continue
		}
		if input.ConfigRevision != "" && pod.Annotations[configRevisionAnnotation] != input.ConfigRevision {
			continue
		}
		target := false
		for _, container := range pod.Spec.Containers {
			if container.Name == "mcp" && container.Image == input.Image {
				target = true
			}
		}
		if !target {
			continue
		}
		value := ""
		for _, status := range pod.Status.ContainerStatuses {
			if status.Name == "mcp" && status.Ready {
				value = imageref.RegistryDigest(status.ImageID, input.Image)
			}
		}
		if value == "" || (found != "" && found != value) {
			return ""
		}
		found = value
	}
	return found
}

// A first retry may request a digest for a Deployment originally started by tag.
// Equality is proven using registry manifest identities before skipping apply.
func (d *Driver) resumeImageMatches(ctx context.Context, client kubernetes.Interface, namespace, existingImage string, input runtime.DeployInput) bool {
	if existingImage == input.Image {
		return true
	}
	pinned := imageref.PinnedDigest(input.Image)
	if pinned == "" {
		return false
	}
	existing := input
	existing.Image = existingImage
	return d.deployedImageDigest(ctx, client, namespace, existing) == pinned
}

func deploymentMcpImage(deployment *appsv1.Deployment) string {
	for _, container := range deployment.Spec.Template.Spec.Containers {
		if container.Name == "mcp" {
			return container.Image
		}
	}
	return ""
}
