package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"

	"github.com/mcp-platform/contracts"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// k8sObjects is the set of typed objects one deploy applies.
type k8sObjects struct {
	deployment  *appsv1.Deployment
	service     *corev1.Service
	hpa         *autoscalingv2.HorizontalPodAutoscaler
	pvcs        []*corev1.PersistentVolumeClaim
	namespace   string
	internalURL string
}

// buildObjects renders the typed objects one deploy applies.
func (d *KubernetesDriver) buildObjects(input DeployInput, namespace string) (*k8sObjects, error) {
	name := k8sResourceName(input.ID)
	labels := instanceLabels(input.ID)
	if input.Runtime.Docker != nil {
		for key, value := range input.Runtime.Docker.Labels {
			labels[key] = value
		}
	}
	objects := &k8sObjects{
		namespace:   namespace,
		internalURL: k8sInternalURL(name, namespace, input.Runtime),
	}

	var volumes []corev1.Volume
	var volumeMounts []corev1.VolumeMount
	if input.Runtime.Docker != nil {
		for index, volumeName := range slices.Sorted(maps.Keys(input.Runtime.Docker.Volumes)) {
			spec := input.Runtime.Docker.Volumes[volumeName]
			claimName := k8sVolumeClaimName(input.ID, volumeName)
			// The Pod volume name is generated, never derived from the volume
			// key: a manifest key may contain dots or exceed 63 characters,
			// neither of which a Pod volume name (a DNS-1123 label) may do, and
			// the claim name is a DNS-1123 *subdomain* anyway. The index is
			// taken from the sorted key order, so the same manifest always
			// yields the same v0/v1/… assignment and the mount below points at
			// exactly the volume that carries the claim.
			podVolumeName := fmt.Sprintf("v%d", index)
			// Size precedence: the volume's own declared size, then the
			// platform-wide default (MCP_PVC_STORAGE), then the historical 1Gi
			// that d.pvcStorage already resolves to.
			storage := spec.StorageSize()
			if storage == "" {
				storage = d.pvcStorage
			}
			claim := &corev1.PersistentVolumeClaim{
				ObjectMeta: metav1.ObjectMeta{Name: claimName, Namespace: namespace, Labels: labels},
				Spec: corev1.PersistentVolumeClaimSpec{
					AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
					Resources: corev1.VolumeResourceRequirements{
						Requests: corev1.ResourceList{corev1.ResourceStorage: storageQuantity(storage)},
					},
				},
			}
			if d.storageClass != "" {
				storageClass := d.storageClass
				claim.Spec.StorageClassName = &storageClass
			}
			objects.pvcs = append(objects.pvcs, claim)
			volumes = append(volumes, corev1.Volume{
				Name: podVolumeName,
				VolumeSource: corev1.VolumeSource{
					PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: claimName},
				},
			})
			volumeMounts = append(volumeMounts, corev1.VolumeMount{
				Name:      podVolumeName,
				MountPath: spec.MountPath(),
			})
		}
	}

	healthPath := input.Runtime.HealthPath
	if healthPath == "" {
		healthPath = defaultK8sHealthPath
	}
	port := int32(input.Runtime.Port)
	container := corev1.Container{
		Name:            "mcp",
		Image:           input.Image,
		ImagePullPolicy: d.imagePullPolicy,
		Ports:           []corev1.ContainerPort{{Name: "mcp", ContainerPort: port}},
		Env:             k8sEnvVars(input.Runtime.Env),
		ReadinessProbe: &corev1.Probe{
			ProbeHandler:     corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: healthPath, Port: intstr.FromInt32(port)}},
			PeriodSeconds:    10,
			TimeoutSeconds:   3,
			FailureThreshold: 3,
		},
		LivenessProbe: &corev1.Probe{
			ProbeHandler:     corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: healthPath, Port: intstr.FromInt32(port)}},
			PeriodSeconds:    10,
			TimeoutSeconds:   3,
			FailureThreshold: 6,
		},
	}
	if len(volumeMounts) > 0 {
		container.VolumeMounts = volumeMounts
	}
	policy := effectiveAutoscaling(input.Runtime, d.autoscalingDefaults)
	if input.Runtime.Docker != nil && input.Runtime.Docker.Resources != nil {
		requirements, err := k8sResourceRequirements(input.Runtime.Docker.Resources,
			policy != nil && policy.CPUUtilization != nil)
		if err != nil {
			return nil, err
		}
		if requirements != nil {
			container.Resources = *requirements
		}
	}

	podSpec := corev1.PodSpec{Containers: []corev1.Container{container}}
	if len(volumes) > 0 {
		podSpec.Volumes = volumes
	}
	if d.imagePullSecret != "" {
		podSpec.ImagePullSecrets = []corev1.LocalObjectReference{{Name: d.imagePullSecret}}
	}
	if d.runtimeClass != "" {
		runtimeClass := d.runtimeClass
		podSpec.RuntimeClassName = &runtimeClass
	}

	replicas := int32(deploymentReplicas(input.Runtime, d.autoscalingDefaults, d.defaultReplicas))
	template := corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{Labels: labels},
		Spec:       podSpec,
	}
	if input.ConfigRevision != "" {
		template.Annotations = map[string]string{configRevisionAnnotation: input.ConfigRevision}
	}
	objects.deployment = &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: template,
		},
	}
	objects.hpa = autoscalingObject(input.ID, input.Runtime, name, namespace, labels, d.autoscalingDefaults, d.autoscalingMetric)
	objects.service = &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels},
		Spec: corev1.ServiceSpec{
			Type:     corev1.ServiceTypeClusterIP,
			Selector: labels,
			Ports:    []corev1.ServicePort{{Port: port, TargetPort: intstr.FromInt32(port)}},
		},
	}
	return objects, nil
}

// k8sResourceName is the prefixed Kubernetes resource name for a deployment id.
// Deployment, Service and PVC share it; they live in different API groups, so a
// matching name never collides.
func k8sResourceName(id string) string { return "mcp-" + id }

// k8sVolumeClaimName is the deterministic PersistentVolumeClaim name for one
// declared volume of one deployment: `mcp-<id>-<volume>-<8 hex of
// sha256(volume)>`, the same composition the Docker driver uses for its named
// volumes.
//
// The digest is what makes the name injective. Both the id and the volume key
// may contain `-`, so ("shop", "db-data") and ("shop-db", "data") would
// otherwise both compose `mcp-shop-db-data` and share one claim — purging
// either instance would then destroy the other's data.
func k8sVolumeClaimName(id, volumeName string) string {
	digest := sha256.Sum256([]byte(volumeName))
	return "mcp-" + id + "-" + volumeName + "-" + hex.EncodeToString(digest[:4])
}

// instanceLabels are the labels every object of an instance carries. The
// instance label keeps the raw id for routing.
func instanceLabels(id string) map[string]string {
	return map[string]string{
		instanceLabel: id,
		appNameLabel:  id,
	}
}

// k8sInternalURL is the in-cluster address the Gateway falls back to.
func k8sInternalURL(name, namespace string, spec contracts.McpRuntimeSpec) string {
	return internalURL(fmt.Sprintf("http://%s.%s.svc:%d", name, namespace, spec.Port), spec)
}

// k8sEnvVars renders a manifest environment map deterministically.
func k8sEnvVars(env map[string]string) []corev1.EnvVar {
	vars := make([]corev1.EnvVar, 0, len(env))
	for _, name := range slices.Sorted(maps.Keys(env)) {
		vars = append(vars, corev1.EnvVar{Name: name, Value: env[name]})
	}
	return vars
}
