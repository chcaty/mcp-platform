package kubernetes

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// applyObjects creates or updates every object idempotently.
func applyObjects(ctx context.Context, clientset kubernetes.Interface, objects *k8sObjects) error {
	for _, claim := range objects.pvcs {
		existing, err := clientset.CoreV1().PersistentVolumeClaims(claim.Namespace).Get(ctx, claim.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			if _, err := clientset.CoreV1().PersistentVolumeClaims(claim.Namespace).Create(ctx, claim, metav1.CreateOptions{}); err != nil {
				return fmt.Errorf("creating persistentvolumeclaim %s: %w", claim.Name, err)
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("reading persistentvolumeclaim %s: %w", claim.Name, err)
		}
		claim.ResourceVersion = existing.ResourceVersion
		// A revision rollback cannot shrink allocated storage or replace the bound
		// volume. Keep the live allocation; the recorded runtime retains its original
		// requested size so history remains an accurate configuration snapshot.
		claim.Spec.VolumeName = existing.Spec.VolumeName
		allocated := existing.Spec.Resources.Requests[corev1.ResourceStorage]
		requested := claim.Spec.Resources.Requests[corev1.ResourceStorage]
		if allocated.Cmp(requested) > 0 {
			if claim.Spec.Resources.Requests == nil {
				claim.Spec.Resources.Requests = corev1.ResourceList{}
			}
			claim.Spec.Resources.Requests[corev1.ResourceStorage] = allocated.DeepCopy()
		}
		if _, err := clientset.CoreV1().PersistentVolumeClaims(claim.Namespace).Update(ctx, claim, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("updating persistentvolumeclaim %s: %w", claim.Name, err)
		}
	}

	deployment := objects.deployment
	existingDeployment, err := clientset.AppsV1().Deployments(deployment.Namespace).Get(ctx, deployment.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		applied, err := clientset.AppsV1().Deployments(deployment.Namespace).Create(ctx, deployment, metav1.CreateOptions{})
		if err != nil {
			return fmt.Errorf("creating deployment %s: %w", deployment.Name, err)
		}
		objects.deployment = applied
	} else if err != nil {
		return fmt.Errorf("reading deployment %s: %w", deployment.Name, err)
	} else {
		deployment.ResourceVersion = existingDeployment.ResourceVersion
		applied, err := clientset.AppsV1().Deployments(deployment.Namespace).Update(ctx, deployment, metav1.UpdateOptions{})
		if err != nil {
			return fmt.Errorf("updating deployment %s: %w", deployment.Name, err)
		}
		objects.deployment = applied
	}

	if objects.hpa != nil {
		hpa := objects.hpa
		existingHPA, err := clientset.AutoscalingV2().HorizontalPodAutoscalers(hpa.Namespace).Get(ctx, hpa.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			if _, err := clientset.AutoscalingV2().HorizontalPodAutoscalers(hpa.Namespace).Create(ctx, hpa, metav1.CreateOptions{}); err != nil {
				return fmt.Errorf("creating horizontalpodautoscaler %s: %w", hpa.Name, err)
			}
		} else if err != nil {
			return fmt.Errorf("reading horizontalpodautoscaler %s: %w", hpa.Name, err)
		} else {
			hpa.ResourceVersion = existingHPA.ResourceVersion
			if _, err := clientset.AutoscalingV2().HorizontalPodAutoscalers(hpa.Namespace).Update(ctx, hpa, metav1.UpdateOptions{}); err != nil {
				return fmt.Errorf("updating horizontalpodautoscaler %s: %w", hpa.Name, err)
			}
		}
	}

	service := objects.service
	existingService, err := clientset.CoreV1().Services(service.Namespace).Get(ctx, service.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		if _, err := clientset.CoreV1().Services(service.Namespace).Create(ctx, service, metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("creating service %s: %w", service.Name, err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading service %s: %w", service.Name, err)
	}
	// A Service's cluster IP is allocated by the API server and is immutable;
	// carrying the live value over is what lets a re-apply succeed at all.
	service.ResourceVersion = existingService.ResourceVersion
	service.Spec.ClusterIP = existingService.Spec.ClusterIP
	service.Spec.ClusterIPs = existingService.Spec.ClusterIPs
	service.Spec.IPFamilies = existingService.Spec.IPFamilies
	service.Spec.IPFamilyPolicy = existingService.Spec.IPFamilyPolicy
	if _, err := clientset.CoreV1().Services(service.Namespace).Update(ctx, service, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("updating service %s: %w", service.Name, err)
	}
	return nil
}
