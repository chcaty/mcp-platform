// Package kubernetes implements runtime.Driver using typed Kubernetes clients.
package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/mcp-platform/manager/internal/foundation/configvalue"
	"github.com/mcp-platform/manager/internal/runtime"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// Kubernetes object identity shared with the TypeScript driver.
const (
	// instanceLabel carries the raw deployment id; the resource *name* is
	// prefixed so MCP instances are easy to identify.
	instanceLabel = "mcp-platform/instance"
	// appNameLabel is the conventional Kubernetes app name label.
	appNameLabel = "app.kubernetes.io/name"
	// configRevisionAnnotation records the config revision a Pod template was
	// rolled out for, so a resume can skip an unchanged rollout.
	configRevisionAnnotation = "mcp-platform/config-revision"
	// mcpAutoscalingMetric is the external metric generated HPAs scale on
	// (Prometheus Adapter rule name). Mirrors MCP_AUTOSCALING_METRIC.
	mcpAutoscalingMetric = "mcp_active_tasks"
	// defaultK8sHealthPath is the readiness/liveness path when none is declared.
	defaultK8sHealthPath = "/health"
	// defaultPVCStorage is the requested size of a manifest volume claim.
	defaultPVCStorage = "1Gi"
	// maxPodLogBytes caps how much of one Pod's log is read into memory.
	maxPodLogBytes = 4 << 20
)

// Options configures the typed client-go Kubernetes driver.
type Options struct {
	// Namespace is the default Kubernetes namespace for MCP instances.
	Namespace string
	// Kubeconfig is an explicit kubeconfig path ("" = clientcmd default rules).
	Kubeconfig string
	// InCluster forces the in-cluster service-account configuration.
	InCluster bool
	// ImagePullPolicy overrides the container image pull policy.
	ImagePullPolicy string
	// RuntimeClass sets the Pod runtimeClassName when non-empty.
	RuntimeClass string
	// Binary is unused by the typed client but kept for parity with the TS env.
	Binary string
	// ImagePullSecret is an image pull secret attached to every deployed Pod.
	ImagePullSecret string
	// StorageClass is the storageClass of every PersistentVolumeClaim the
	// driver creates.
	StorageClass string
}

// Driver is the Kubernetes runtime driver: a Deployment plus a
// ClusterIP Service, never exposed publicly. It speaks the typed client-go API
// rather than shelling out to kubectl, so it needs no kubectl binary and no
// generated in-cluster kubeconfig.
type Driver struct {
	namespace       string
	kubeconfig      string
	inCluster       bool
	imagePullPolicy corev1.PullPolicy
	runtimeClass    string
	binary          string
	rolloutTimeout  time.Duration

	imagePullSecret string
	storageClass    string
	pvcStorage      string
	defaultReplicas *int

	autoscalingDefaults *autoscalingDefaults
	autoscalingMetric   string

	mu     sync.Mutex
	client kubernetes.Interface

	podsMu           sync.Mutex
	podsReadFailures map[string]struct{}
	podCacheMu       sync.Mutex
	podCache         *podCache
}

// Interface assertion: the Kubernetes driver implements the runtime port.
var _ runtime.Driver = (*Driver)(nil)

// New builds a typed client-go driver.
//
// Client construction is deliberately lazy: no API server is contacted here, so
// the Manager starts normally in an environment where Kubernetes is configured
// but not (yet) reachable, and the first real operation reports the connection
// error instead of process startup failing.
func New(options Options) (*Driver, error) {
	namespace := strings.TrimSpace(options.Namespace)
	if namespace == "" {
		namespace = "default"
	}
	pullPolicy := corev1.PullIfNotPresent
	if configured := strings.TrimSpace(options.ImagePullPolicy); configured != "" {
		pullPolicy = corev1.PullPolicy(configured)
	}
	defaults := k8sRuntimeDefaultsFromEnv()
	pvcStorage := strings.TrimSpace(os.Getenv("MCP_PVC_STORAGE"))
	if pvcStorage == "" {
		pvcStorage = defaultPVCStorage
	} else if _, err := resource.ParseQuantity(pvcStorage); err != nil {
		slog.Warn("ignoring invalid MCP_PVC_STORAGE; using the default",
			"value", pvcStorage, "default", defaultPVCStorage, "error", err)
		pvcStorage = defaultPVCStorage
	}
	return &Driver{
		namespace:           namespace,
		kubeconfig:          strings.TrimSpace(options.Kubeconfig),
		inCluster:           options.InCluster,
		imagePullPolicy:     pullPolicy,
		runtimeClass:        strings.TrimSpace(options.RuntimeClass),
		binary:              strings.TrimSpace(options.Binary),
		rolloutTimeout:      configvalue.DurationFromEnv("MCP_DEPLOY_HEALTH_TIMEOUT_MS", 120*time.Second),
		imagePullSecret:     kubeImagePullSecret(options.ImagePullSecret),
		storageClass:        kubeStorageClass(options.StorageClass),
		pvcStorage:          pvcStorage,
		defaultReplicas:     defaults.DefaultReplicas,
		autoscalingDefaults: defaults.Autoscaling,
		autoscalingMetric:   defaults.AutoscalingMetric,
		podsReadFailures:    make(map[string]struct{}),
	}, nil
}

// kubeImagePullSecret resolves the image pull secret attached to every deployed
// Pod.
//
// MCP_KUBE_IMAGE_PULL_SECRET is the name the deployment templates set and the
// one the removed apps/manager/src/main.ts reads. The driver used to read
// MCP_IMAGE_PULL_SECRET instead, so a private registry configured through
// compose or Helm left every Pod in ImagePullBackOff. The unprefixed name is
// still accepted so a local environment is not silently ignored; the documented
// name wins.
func kubeImagePullSecret(configured string) string {
	return configvalue.FirstNonEmpty(
		strings.TrimSpace(configured),
		strings.TrimSpace(os.Getenv("MCP_KUBE_IMAGE_PULL_SECRET")),
		strings.TrimSpace(os.Getenv("MCP_IMAGE_PULL_SECRET")),
	)
}

// kubeStorageClass resolves the storageClass of the PersistentVolumeClaims the
// driver creates. It follows the same naming rule as kubeImagePullSecret: the
// driver read MCP_STORAGE_CLASS_NAME while the templates set
// MCP_KUBE_STORAGE_CLASS, so every PVC silently lost its storage class.
func kubeStorageClass(configured string) string {
	return configvalue.FirstNonEmpty(
		strings.TrimSpace(configured),
		strings.TrimSpace(os.Getenv("MCP_KUBE_STORAGE_CLASS")),
		strings.TrimSpace(os.Getenv("MCP_STORAGE_CLASS_NAME")),
	)
}

// Kind returns "kubernetes".
func (d *Driver) Kind() string { return "kubernetes" }

// Deploy creates or updates the Deployment, Service and optional
// HorizontalPodAutoscaler, then waits for the rollout to become Available.
func (d *Driver) Deploy(ctx context.Context, input runtime.DeployInput) (runtime.DeployResult, error) {
	log := runtime.LogSink(input.OnLog)
	name := k8sResourceName(input.ID)
	namespace := strings.TrimSpace(input.Namespace)
	if namespace == "" {
		namespace = d.namespace
	}
	clientset, err := d.clientset()
	if err != nil {
		return runtime.DeployResult{}, err
	}

	// Resume-from-failure: applying is already idempotent, so the only work
	// worth skipping on a retry is the rollout wait when it already passed.
	if input.Resume {
		existing, err := clientset.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			return runtime.DeployResult{}, fmt.Errorf("reading deployment %s for resume: %w", name, err)
		}
		if err == nil && deploymentMcpImage(existing) != "" &&
			(input.ConfigRevision == "" || existing.Spec.Template.Annotations[configRevisionAnnotation] == input.ConfigRevision) &&
			rolloutComplete(existing) && rolloutFailure(existing) == nil &&
			d.resumeImageMatches(ctx, clientset, namespace, deploymentMcpImage(existing), input) {
			url := k8sInternalURL(name, namespace, input.Runtime)
			log(fmt.Sprintf("[deploy] resume: deployment/%s rollout complete, skipping re-apply", name))
			return runtime.DeployResult{InternalURL: url, Digest: d.deployedImageDigest(ctx, clientset, namespace, input)}, nil
		}
		log("[deploy] resume: rollout incomplete or changed, re-applying (idempotent)…")
	}

	objects, err := d.buildObjects(input, namespace)
	if err != nil {
		return runtime.DeployResult{}, err
	}
	log(fmt.Sprintf("[deploy] applying manifests (namespace %s)…", namespace))
	if err := applyObjects(ctx, clientset, objects); err != nil {
		return runtime.DeployResult{}, fmt.Errorf("applying manifests for %s: %w", name, err)
	}
	log(fmt.Sprintf("[deploy] deployment/%s created", name))

	// Applying never prunes, and the HPA is not part of the Deployment: an MCP
	// that dropped runtime.autoscaling would otherwise keep the HPA from its
	// previous deploy, sizing the Deployment against the author's old intent
	// until remove(). Deleting before the rollout wait also stops a stale HPA
	// from immediately scaling the replica count this apply just set.
	if objects.hpa == nil {
		err := clientset.AutoscalingV2().HorizontalPodAutoscalers(namespace).Delete(ctx, name, metav1.DeleteOptions{})
		switch {
		case err == nil:
			log(fmt.Sprintf("[deploy] no autoscaling declared: removed any horizontalpodautoscaler/%s", name))
		case apierrors.IsNotFound(err):
		default:
			slog.Warn("[deploy] could not prune horizontalpodautoscaler", "name", name, "error", err)
		}
	}

	if err := d.waitForRollout(ctx, clientset, objects.deployment, log); err != nil {
		return runtime.DeployResult{}, err
	}
	log("[deploy] rollout complete, healthy at " + objects.internalURL)
	digest := d.deployedImageDigest(ctx, clientset, namespace, input)
	if digest == "" {
		log("[deploy] replicas did not report one registry manifest digest; future recovery uses the recorded image tag")
	}
	return runtime.DeployResult{InternalURL: objects.internalURL, Digest: digest}, nil
}

// Remove deletes the Deployment, Service and HorizontalPodAutoscaler of an
// instance, and — only when the caller opts in — its PersistentVolumeClaims.
// Missing objects are not an error.
func (d *Driver) Remove(ctx context.Context, id string, options runtime.RemoveOptions) error {
	clientset, err := d.clientset()
	if err != nil {
		return err
	}
	name := k8sResourceName(id)
	propagation := metav1.DeletePropagationBackground
	deleteOptions := metav1.DeleteOptions{PropagationPolicy: &propagation}
	var failures []error
	if err := clientset.AppsV1().Deployments(d.namespace).Delete(ctx, name, deleteOptions); err != nil && !apierrors.IsNotFound(err) {
		failures = append(failures, fmt.Errorf("deleting deployment %s: %w", name, err))
	}
	if err := clientset.CoreV1().Services(d.namespace).Delete(ctx, name, deleteOptions); err != nil && !apierrors.IsNotFound(err) {
		failures = append(failures, fmt.Errorf("deleting service %s: %w", name, err))
	}
	if err := clientset.AutoscalingV2().HorizontalPodAutoscalers(d.namespace).Delete(ctx, name, deleteOptions); err != nil && !apierrors.IsNotFound(err) {
		failures = append(failures, fmt.Errorf("deleting horizontalpodautoscaler %s: %w", name, err))
	}
	if options.PurgeStorage {
		// Selected by the instance label rather than by the names the current
		// manifest declares: renaming or dropping a volume from mcp.yaml leaves a
		// PVC that no manifest references any more, and reclaiming that orphan is
		// the point of a purge. An instance without storage matches nothing, so
		// there is no not-found case to tolerate.
		selector := metav1.ListOptions{LabelSelector: instanceLabel + "=" + id}
		if err := clientset.CoreV1().PersistentVolumeClaims(d.namespace).DeleteCollection(ctx, deleteOptions, selector); err != nil && !apierrors.IsNotFound(err) {
			failures = append(failures, fmt.Errorf("deleting persistentvolumeclaims of %s: %w", id, err))
		}
	}
	return errors.Join(failures...)
}

// clientset returns the lazily constructed typed client. A construction failure
// is not cached: a transiently unreachable API server must not poison the
// driver for the rest of the process lifetime.
func (d *Driver) clientset() (kubernetes.Interface, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.client != nil {
		return d.client, nil
	}
	config, err := d.restConfig()
	if err != nil {
		return nil, err
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("creating Kubernetes client: %w", err)
	}
	d.client = client
	return client, nil
}

// restConfig resolves the client configuration from the in-cluster service
// account or from a kubeconfig.
func (d *Driver) restConfig() (*rest.Config, error) {
	if d.inCluster {
		config, err := rest.InClusterConfig()
		if err != nil {
			return nil, fmt.Errorf("in-cluster Kubernetes configuration is unavailable: %w", err)
		}
		return config, nil
	}
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	if d.kubeconfig != "" {
		rules.ExplicitPath = d.kubeconfig
	}
	config, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("loading Kubernetes configuration: %w", err)
	}
	return config, nil
}
