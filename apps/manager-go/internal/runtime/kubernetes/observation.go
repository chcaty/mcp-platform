package kubernetes

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"sort"
	"strconv"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/ctxwait"
	"github.com/mcp-platform/manager/internal/runtime"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// Status maps the Deployment's Available condition onto the runtime status
// vocabulary.
func (d *Driver) Status(ctx context.Context, id string) (runtime.Status, error) {
	clientset, err := d.clientset()
	if err != nil {
		return runtime.StatusError, err
	}
	name := k8sResourceName(id)
	deployment, err := clientset.AppsV1().Deployments(d.namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return runtime.StatusMissing, nil
	}
	if err != nil {
		return runtime.StatusError, fmt.Errorf("reading deployment %s: %w", name, err)
	}
	return kubernetesRuntimeStatus(deployment), nil
}

func kubernetesRuntimeStatus(deployment *appsv1.Deployment) runtime.Status {
	if rolloutFailure(deployment) != nil {
		return runtime.StatusError
	}
	if rolloutComplete(deployment) {
		return runtime.StatusHealthy
	}
	return runtime.StatusStarting
}

func (d *Driver) Observe(ctx context.Context, id string, spec contracts.McpRuntimeSpec) (runtime.Observation, error) {
	clientset, err := d.clientset()
	if err != nil {
		return runtime.Observation{}, err
	}
	name := k8sResourceName(id)
	deployment, err := clientset.AppsV1().Deployments(d.namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return runtime.Observation{Status: runtime.StatusMissing}, nil
	}
	if err != nil {
		return runtime.Observation{}, err
	}
	pods, err := d.ListPods(ctx, id, spec)
	if err != nil {
		return runtime.Observation{}, err
	}
	return runtime.Observation{
		Status: kubernetesRuntimeStatus(deployment), InternalURL: k8sInternalURL(name, d.namespace, spec), Pods: pods,
		Image: deploymentMcpImage(deployment), ConfigRevision: deployment.Spec.Template.Annotations[configRevisionAnnotation],
	}, nil
}

// ListPods enumerates the Pods backing one MCP instance, addressed directly by
// IP.
//
// The Gateway dials each Pod instead of the ClusterIP Service, so a task
// created on one replica can be resumed on that same replica. The Service stays
// published as the fallback address.
//
// A successful empty list means no routable replicas. A failed read returns an
// error so the caller can preserve the last-known-good list.
func (d *Driver) ListPods(ctx context.Context, id string, spec contracts.McpRuntimeSpec) ([]contracts.DeploymentPod, error) {
	items, cached, err := d.cachedPods(ctx, id)
	if !cached {
		clientset, clientErr := d.clientset()
		if clientErr != nil {
			return nil, clientErr
		}
		pods, listErr := clientset.CoreV1().Pods(d.namespace).List(ctx, metav1.ListOptions{LabelSelector: instanceLabel + "=" + id})
		err = listErr
		if err == nil {
			items = pods.Items
		}
	}
	if err != nil {
		// Log transitions, while still returning the error to distinguish an
		// unavailable API from an authoritative empty set.
		if d.markPodsReadFailure(id) {
			slog.Warn("[topology] reading replicas failed; keeping the last published replica list", "id", id, "error", err)
		}
		return nil, fmt.Errorf("listing pods for %s: %w", id, err)
	}
	if d.clearPodsReadFailure(id) {
		slog.Info("[topology] reading replicas recovered; the replica list is live again", "id", id)
	}
	return podsFromPodItems(items, spec.Port), nil
}

// rolloutComplete deliberately does not use Available: old replicas can keep
// that condition true while every replacement is failing its readiness gate.
func rolloutComplete(deployment *appsv1.Deployment) bool {
	desired := int32(1)
	if deployment.Spec.Replicas != nil {
		desired = *deployment.Spec.Replicas
	}
	return !deployment.Spec.Paused && deployment.Status.ObservedGeneration >= deployment.Generation &&
		deployment.Status.UpdatedReplicas == desired && deployment.Status.Replicas == desired &&
		deployment.Status.ReadyReplicas == desired && deployment.Status.AvailableReplicas == desired &&
		deployment.Status.UnavailableReplicas == 0 &&
		(deployment.Status.TerminatingReplicas == nil || *deployment.Status.TerminatingReplicas == 0)
}

func rolloutFailure(deployment *appsv1.Deployment) error {
	// Conditions from an earlier generation do not describe this operation.
	if deployment.Status.ObservedGeneration < deployment.Generation {
		return nil
	}
	for _, condition := range deployment.Status.Conditions {
		if condition.Type == appsv1.DeploymentProgressing && condition.Status == corev1.ConditionFalse && condition.Reason == "ProgressDeadlineExceeded" {
			return fmt.Errorf("deployment %s rollout failed: %s", deployment.Name, condition.Message)
		}
	}
	return nil
}

// waitForRollout follows the generation returned by this operation's write.
// A later pod template cannot satisfy this operation's completion gate. Replica-
// only generation advances (including HPA scaling) retain the target template.
func (d *Driver) waitForRollout(ctx context.Context, clientset kubernetes.Interface, target *appsv1.Deployment, log func(string)) error {
	timeout := d.rolloutTimeout
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	log = runtime.LogSink(log)
	log(fmt.Sprintf("[deploy] waiting for rollout (timeout %ds)…", int(timeout.Seconds())))
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("deployment %s rollout cancelled or timed out: %w", target.Name, err)
		}
		deployment, err := clientset.AppsV1().Deployments(target.Namespace).Get(ctx, target.Name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("deployment %s rollout failed: %w", target.Name, err)
		}
		if deployment.UID != target.UID || deployment.Generation < target.Generation ||
			!apiequality.Semantic.DeepEqual(deployment.Spec.Template, target.Spec.Template) {
			return fmt.Errorf("deployment %s rollout was superseded (target generation %d, observed %d)", target.Name, target.Generation, deployment.Generation)
		}
		if deployment.Spec.Paused {
			return fmt.Errorf("deployment %s rollout is paused", target.Name)
		}
		if err := rolloutFailure(deployment); err != nil {
			return err
		}
		if rolloutComplete(deployment) {
			return nil
		}
		if !ctxwait.Sleep(ctx, time.Second) {
			return fmt.Errorf("deployment %s rollout cancelled or timed out: %w", target.Name, ctx.Err())
		}
	}
}

// markPodsReadFailure records a failed replica listing and reports whether this
// is the transition into failure.
func (d *Driver) markPodsReadFailure(id string) bool {
	d.podsMu.Lock()
	defer d.podsMu.Unlock()
	if _, seen := d.podsReadFailures[id]; seen {
		return false
	}
	if d.podsReadFailures == nil {
		d.podsReadFailures = make(map[string]struct{})
	}
	d.podsReadFailures[id] = struct{}{}
	return true
}

// clearPodsReadFailure reports whether a previously failing replica listing
// recovered.
func (d *Driver) clearPodsReadFailure(id string) bool {
	d.podsMu.Lock()
	defer d.podsMu.Unlock()
	if _, seen := d.podsReadFailures[id]; !seen {
		return false
	}
	delete(d.podsReadFailures, id)
	return true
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
			URL:    "http://" + net.JoinHostPort(pod.Status.PodIP, strconv.Itoa(port)),
			Status: status,
		})
	}
	sort.Slice(pods, func(left, right int) bool { return pods[left].PodID < pods[right].PodID })
	return pods
}
