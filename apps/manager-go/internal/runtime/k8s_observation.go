package runtime

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/mcp-platform/contracts"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// Status maps the Deployment's Available condition onto the runtime status
// vocabulary.
func (d *KubernetesDriver) Status(ctx context.Context, id string) (RuntimeStatus, error) {
	clientset, err := d.clientset()
	if err != nil {
		return StatusError, err
	}
	name := k8sResourceName(id)
	deployment, err := clientset.AppsV1().Deployments(d.namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return StatusMissing, nil
	}
	if err != nil {
		return StatusError, fmt.Errorf("reading deployment %s: %w", name, err)
	}
	if conditionTrue(deployment.Status.Conditions, appsv1.DeploymentAvailable) {
		return StatusHealthy, nil
	}
	if len(deployment.Status.Conditions) == 0 {
		return StatusStarting, nil
	}
	return StatusError, nil
}

// ListPods enumerates the Pods backing one MCP instance, addressed directly by
// IP.
//
// The Gateway dials each Pod instead of the ClusterIP Service, so a task
// created on one replica can be resumed on that same replica. The Service stays
// published as the fallback address.
//
// An empty list means "no information", never "no replicas": the caller keeps
// the previously published list, so the Gateway keeps dialing the replicas it
// already knows rather than blanking the route.
func (d *KubernetesDriver) ListPods(ctx context.Context, id string, spec contracts.McpRuntimeSpec) ([]contracts.DeploymentPod, error) {
	clientset, err := d.clientset()
	if err != nil {
		return nil, err
	}
	pods, err := clientset.CoreV1().Pods(d.namespace).List(ctx, metav1.ListOptions{
		LabelSelector: instanceLabel + "=" + id,
	})
	if err != nil {
		// Not an error for the caller — it keeps the replicas it already
		// published — but it must not be invisible either, or an apiserver
		// outage looks exactly like a healthy steady state. Logged on the
		// transition only, or one line would be emitted per MCP per tick.
		if d.markPodsReadFailure(id) {
			slog.Warn("[topology] reading replicas failed; keeping the last published replica list", "id", id, "error", err)
		}
		return nil, nil
	}
	if d.clearPodsReadFailure(id) {
		slog.Info("[topology] reading replicas recovered; the replica list is live again", "id", id)
	}
	return podsFromPodItems(pods.Items, spec.Port), nil
}

// deploymentAvailable reads the Available condition and the rolled-out config
// revision of an existing Deployment.
func (d *KubernetesDriver) deploymentAvailable(ctx context.Context, clientset kubernetes.Interface, namespace, name string) (bool, string) {
	deployment, err := clientset.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return false, ""
	}
	revision := ""
	if annotations := deployment.Spec.Template.Annotations; annotations != nil {
		revision = annotations[configRevisionAnnotation]
	}
	return conditionTrue(deployment.Status.Conditions, appsv1.DeploymentAvailable), revision
}

// waitForRollout polls the Deployment until the applied generation is
// Available, the progress deadline is exceeded, the context ends or the
// rollout timeout expires.
func (d *KubernetesDriver) waitForRollout(ctx context.Context, clientset kubernetes.Interface, namespace, name string, log func(string)) error {
	timeout := d.rolloutTimeout
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	log(fmt.Sprintf("[deploy] waiting for rollout (timeout %ds)…", int(timeout.Seconds())))
	deadline := time.Now().Add(timeout)
	for {
		deployment, err := clientset.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("deployment %s rollout failed: %w", name, err)
		}
		for _, condition := range deployment.Status.Conditions {
			if condition.Type == appsv1.DeploymentProgressing && condition.Reason == "ProgressDeadlineExceeded" {
				return fmt.Errorf("deployment %s rollout failed: %s", name, condition.Message)
			}
		}
		if deployment.Status.ObservedGeneration >= deployment.Generation &&
			conditionTrue(deployment.Status.Conditions, appsv1.DeploymentAvailable) {
			return nil
		}
		if ctx.Err() != nil {
			return fmt.Errorf("deployment %s rollout cancelled: %w", name, ctx.Err())
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("deployment %s rollout timed out after %s", name, timeout)
		}
		if !sleepContext(ctx, time.Second) {
			return fmt.Errorf("deployment %s rollout cancelled: %w", name, ctx.Err())
		}
	}
}

// markPodsReadFailure records a failed replica listing and reports whether this
// is the transition into failure.
func (d *KubernetesDriver) markPodsReadFailure(id string) bool {
	d.podsMu.Lock()
	defer d.podsMu.Unlock()
	if _, seen := d.podsReadFailures[id]; seen {
		return false
	}
	d.podsReadFailures[id] = struct{}{}
	return true
}

// clearPodsReadFailure reports whether a previously failing replica listing
// recovered.
func (d *KubernetesDriver) clearPodsReadFailure(id string) bool {
	d.podsMu.Lock()
	defer d.podsMu.Unlock()
	if _, seen := d.podsReadFailures[id]; !seen {
		return false
	}
	delete(d.podsReadFailures, id)
	return true
}

// conditionTrue reports whether a condition of the given type is True.
func conditionTrue(conditions []appsv1.DeploymentCondition, conditionType appsv1.DeploymentConditionType) bool {
	for _, condition := range conditions {
		if condition.Type == conditionType {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

// podsFromPodItems converts typed Pods into directly addressable replicas.
//
// Only replicas the Gateway can actually use are returned: a Ready, Running Pod
// ("ready") and a terminating Pod that still has an IP ("draining", so
// in-flight tasks keep resolving). A Pod still starting has no address worth
// publishing. The result is sorted by Pod name so two snapshots of the same
// topology are byte-identical.
func podsFromPodItems(items []corev1.Pod, port int) []contracts.DeploymentPod {
	pods := make([]contracts.DeploymentPod, 0, len(items))
	for index := range items {
		pod := &items[index]
		if pod.Name == "" || pod.Status.PodIP == "" {
			continue
		}
		draining := !pod.DeletionTimestamp.IsZero()
		ready := false
		for _, condition := range pod.Status.Conditions {
			if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
				ready = true
				break
			}
		}
		if !draining && !(ready && pod.Status.Phase == corev1.PodRunning) {
			continue
		}
		status := contracts.PodStatusReady
		if draining {
			status = contracts.PodStatusDraining
		}
		pods = append(pods, contracts.DeploymentPod{
			PodID:  pod.Name,
			URL:    fmt.Sprintf("http://%s:%d", pod.Status.PodIP, port),
			Status: status,
		})
	}
	sort.Slice(pods, func(left, right int) bool { return pods[left].PodID < pods[right].PodID })
	return pods
}
