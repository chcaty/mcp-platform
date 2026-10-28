package kubernetes

import (
	"log/slog"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/mcp-platform/contracts"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// --- Autoscaling policy ---

// autoscalingDefaults mirrors the TS McpAutoscalingDefaults: every bound is
// optional, and only a bound the operator actually set participates.
type autoscalingDefaults struct {
	Enabled                     *bool
	MinReplicas                 *int
	MaxReplicas                 *int
	TargetActiveTasksPerReplica *float64
	CPUUtilization              *float64
}

// effectiveAutoscalingPolicy is the autoscaling policy in force for one MCP,
// with every bound resolved.
type effectiveAutoscalingPolicy struct {
	MinReplicas                 int
	MaxReplicas                 int
	TargetActiveTasksPerReplica float64
	CPUUtilization              *float64
}

// k8sRuntimeDefaults is the platform-wide runtime configuration this driver was
// constructed with, parsed from the environment the Helm chart sets.
type k8sRuntimeDefaults struct {
	DefaultReplicas   *int
	Autoscaling       *autoscalingDefaults
	AutoscalingMetric string
}

// effectiveAutoscaling resolves the autoscaling declaration that actually
// applies to an MCP: its own manifest block first, then the platform-wide
// defaults. It returns nil when autoscaling is off, which is the default
// everywhere.
func effectiveAutoscaling(spec contracts.McpRuntimeSpec, defaults *autoscalingDefaults) *effectiveAutoscalingPolicy {
	declared := spec.Autoscaling
	enabled := false
	switch {
	case declared != nil:
		enabled = declared.Enabled
	case defaults != nil && defaults.Enabled != nil:
		enabled = *defaults.Enabled
	}
	if !enabled {
		return nil
	}
	minReplicas := contracts.MCPAutoscalingDefaults().MinReplicas
	if defaults != nil && defaults.MinReplicas != nil && *defaults.MinReplicas > 0 {
		minReplicas = *defaults.MinReplicas
	}
	if declared != nil && declared.MinReplicas > 0 {
		minReplicas = declared.MinReplicas
	}
	maxReplicas := contracts.MCPAutoscalingDefaults().MaxReplicas
	if defaults != nil && defaults.MaxReplicas != nil && *defaults.MaxReplicas > 0 {
		maxReplicas = *defaults.MaxReplicas
	}
	if declared != nil && declared.MaxReplicas > 0 {
		maxReplicas = declared.MaxReplicas
	}
	// Clamp instead of rejecting: the platform-wide default can be narrower than
	// one manifest's explicit floor.
	if maxReplicas < minReplicas {
		maxReplicas = minReplicas
	}
	target := contracts.MCPAutoscalingDefaults().TargetActiveTasksPerReplica
	if defaults != nil && defaults.TargetActiveTasksPerReplica != nil {
		target = *defaults.TargetActiveTasksPerReplica
	}
	if declared != nil && declared.TargetActiveTasksPerReplica > 0 {
		target = declared.TargetActiveTasksPerReplica
	}
	// Opt-in only: no default, so an existing deployment's HPA keeps exactly one
	// metric until someone asks for CPU-based scaling.
	var cpuUtilization *float64
	switch {
	case declared != nil && declared.CPUUtilization > 0:
		value := declared.CPUUtilization
		cpuUtilization = &value
	case defaults != nil && defaults.CPUUtilization != nil:
		value := *defaults.CPUUtilization
		cpuUtilization = &value
	}
	if cpuUtilization != nil && (*cpuUtilization <= 0 || *cpuUtilization > 100) {
		cpuUtilization = nil
	}
	return &effectiveAutoscalingPolicy{
		MinReplicas:                 minReplicas,
		MaxReplicas:                 maxReplicas,
		TargetActiveTasksPerReplica: target,
		CPUUtilization:              cpuUtilization,
	}
}

// deploymentReplicas is the desired replica count for the Deployment manifest.
//
// With autoscaling on, the HPA owns the count and the Deployment only supplies a
// starting point, so it starts at minReplicas. With autoscaling off it is
// runtime.replicas, then the platform default, then 1.
func deploymentReplicas(spec contracts.McpRuntimeSpec, defaults *autoscalingDefaults, defaultReplicas *int) int {
	if policy := effectiveAutoscaling(spec, defaults); policy != nil {
		return policy.MinReplicas
	}
	if spec.Replicas > 0 {
		return spec.Replicas
	}
	if defaultReplicas != nil && *defaultReplicas > 0 {
		return *defaultReplicas
	}
	return 1
}

// autoscalingObject renders the HorizontalPodAutoscaler for one MCP, or nil when
// autoscaling is not enabled.
//
// The primary metric is an *external* one fed by the Gateway's Task Store rather
// than CPU: for an IO-bound MCP proxy the CPU signal lags the queue it is meant
// to track. The selector value is the MCP/server id, which is what the Gateway
// labels its mcp_active_tasks sample with.
func autoscalingObject(id string, spec contracts.McpRuntimeSpec, name, namespace string, labels map[string]string,
	defaults *autoscalingDefaults, configuredMetric string) *autoscalingv2.HorizontalPodAutoscaler {
	policy := effectiveAutoscaling(spec, defaults)
	if policy == nil {
		return nil
	}
	metricName := strings.TrimSpace(configuredMetric)
	if metricName == "" {
		metricName = strings.TrimSpace(os.Getenv("MCP_AUTOSCALING_METRIC"))
	}
	if metricName == "" {
		metricName = mcpAutoscalingMetric
	}
	metrics := []autoscalingv2.MetricSpec{{
		Type: autoscalingv2.ExternalMetricSourceType,
		External: &autoscalingv2.ExternalMetricSource{
			Metric: autoscalingv2.MetricIdentifier{
				Name:     metricName,
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"server_id": id}},
			},
			Target: autoscalingv2.MetricTarget{
				Type:         autoscalingv2.AverageValueMetricType,
				AverageValue: quantityPointer(formatFloat(policy.TargetActiveTasksPerReplica)),
			},
		},
	}}
	// An *additional* metric, never a replacement. Kubernetes computes the
	// desired replicas from every metric and takes the largest, so CPU can only
	// make the HPA scale up sooner — it cannot weaken the task signal.
	var cpus float64
	if spec.Docker != nil && spec.Docker.Resources != nil {
		cpus = spec.Docker.Resources.CPUs
	}
	if policy.CPUUtilization != nil {
		if cpus == 0 {
			// Not a hard failure: the HPA still scales on tasks. But a
			// Utilization target with no request would leave TARGETS at
			// <unknown> forever, so say exactly what is missing.
			slog.Warn("runtime.autoscaling.cpuUtilization is set but runtime.docker.resources.cpus is not, so the CPU metric is skipped "+
				"(Kubernetes measures utilization against requests, not limits). Set resources.cpus to enable it.",
				"deployment", name)
		} else {
			utilization := int32(*policy.CPUUtilization)
			metrics = append(metrics, autoscalingv2.MetricSpec{
				Type: autoscalingv2.ResourceMetricSourceType,
				Resource: &autoscalingv2.ResourceMetricSource{
					Name: corev1.ResourceCPU,
					Target: autoscalingv2.MetricTarget{
						Type:               autoscalingv2.UtilizationMetricType,
						AverageUtilization: &utilization,
					},
				},
			})
		}
	}
	minReplicas := int32(policy.MinReplicas)
	stabilizationWindow := int32(300)
	scaleDownPeriod := int32(60)
	return &autoscalingv2.HorizontalPodAutoscaler{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels},
		Spec: autoscalingv2.HorizontalPodAutoscalerSpec{
			ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{
				APIVersion: "apps/v1",
				Kind:       "Deployment",
				Name:       name,
			},
			MinReplicas: &minReplicas,
			MaxReplicas: int32(policy.MaxReplicas),
			Metrics:     metrics,
			// Scale down slowly and only a fraction at a time: a replica can only
			// be removed once its own tasks finish, so an aggressive policy would
			// churn Pods and strand in-flight work. Scale *up* is deliberately
			// left at the Kubernetes default.
			Behavior: &autoscalingv2.HorizontalPodAutoscalerBehavior{
				ScaleDown: &autoscalingv2.HPAScalingRules{
					StabilizationWindowSeconds: &stabilizationWindow,
					Policies: []autoscalingv2.HPAScalingPolicy{{
						Type:          autoscalingv2.PercentScalingPolicy,
						Value:         50,
						PeriodSeconds: scaleDownPeriod,
					}},
				},
			},
		},
	}
}

// k8sRuntimeDefaultsFromEnv parses the platform-wide runtime defaults the Helm
// chart sets. When nothing is set the result is completely empty, which is what
// keeps an existing deployment unaffected.
func k8sRuntimeDefaultsFromEnv() k8sRuntimeDefaults {
	defaults := k8sRuntimeDefaults{}
	if value, ok := positiveIntEnv("MCP_DEFAULT_REPLICAS"); ok {
		defaults.DefaultReplicas = &value
	}
	minReplicas, hasMin := positiveIntEnv("MCP_AUTOSCALING_MIN_REPLICAS")
	maxReplicas, hasMax := positiveIntEnv("MCP_AUTOSCALING_MAX_REPLICAS")
	target, hasTarget := positiveIntEnv("MCP_AUTOSCALING_TARGET_ACTIVE_TASKS")
	cpuUtilization, hasCPU := percentageEnv("MCP_AUTOSCALING_CPU_UTILIZATION")
	// Only an explicit `true` turns autoscaling on: a typo must not silently
	// change every MCP's replica behaviour.
	enabled := strings.EqualFold(strings.TrimSpace(os.Getenv("MCP_AUTOSCALING_ENABLED")), "true")
	if enabled || hasMin || hasMax || hasTarget || hasCPU {
		policy := &autoscalingDefaults{Enabled: &enabled}
		if hasMin {
			policy.MinReplicas = &minReplicas
		}
		if hasMax {
			policy.MaxReplicas = &maxReplicas
		}
		if hasTarget {
			targetValue := float64(target)
			policy.TargetActiveTasksPerReplica = &targetValue
		}
		if hasCPU {
			policy.CPUUtilization = &cpuUtilization
		}
		defaults.Autoscaling = policy
	}
	defaults.AutoscalingMetric = strings.TrimSpace(os.Getenv("MCP_AUTOSCALING_METRIC"))
	return defaults
}

// PlatformAutoscalingDefaults resolves the platform-wide MCP_AUTOSCALING_* values
// in the contracts shape the route publisher consumes.
//
// The composition root resolves this tuple once and hands the same value to both
// consumers — the runtime driver that generates each MCP's HPA, and the control
// plane that publishes the Gateway's admission target — so the two can never
// disagree on the number. Mirrors `const runtimeDefaults = k8sRuntimeDefaultsFromEnv()`
// in the removed apps/manager/src/main.ts.
func PlatformAutoscalingDefaults() *contracts.McpAutoscalingSpec {
	return autoscalingSpec(k8sRuntimeDefaultsFromEnv().Autoscaling)
}

// autoscalingSpec converts the driver's internal defaults into the published
// shape. A nil policy stays nil: "no MCP_AUTOSCALING_* configured" is different
// from "autoscaling explicitly disabled", and only the former should fall back
// to each manifest's own declaration.
func autoscalingSpec(policy *autoscalingDefaults) *contracts.McpAutoscalingSpec {
	if policy == nil {
		return nil
	}
	spec := &contracts.McpAutoscalingSpec{}
	if policy.Enabled != nil {
		spec.Enabled = *policy.Enabled
	}
	if policy.MinReplicas != nil {
		spec.MinReplicas = *policy.MinReplicas
	}
	if policy.MaxReplicas != nil {
		spec.MaxReplicas = *policy.MaxReplicas
	}
	if policy.TargetActiveTasksPerReplica != nil {
		spec.TargetActiveTasksPerReplica = *policy.TargetActiveTasksPerReplica
	}
	if policy.CPUUtilization != nil {
		spec.CPUUtilization = *policy.CPUUtilization
	}
	return spec
}

// positiveIntEnv reads a strictly positive integer environment variable.
func positiveIntEnv(name string) (int, bool) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return 0, false
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed <= 0 {
		return 0, false
	}
	return parsed, true
}

// percentageEnv reads a CPU-utilization percentage in (0, 100].
//
// `0` — the Helm chart's "unset" — and anything outside the range are dropped
// rather than clamped: an unparsable target must not start emitting a Resource
// metric for every MCP.
func percentageEnv(name string) (float64, bool) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return 0, false
	}
	parsed, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed <= 0 || parsed > 100 {
		return 0, false
	}
	return parsed, true
}
