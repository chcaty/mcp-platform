package kubernetes

import (
	"testing"

	"github.com/mcp-platform/contracts"
)

// TestPlatformAutoscalingDefaults pins the MCP_AUTOSCALING_* resolution the
// composition root hands to both the HPA generator and the route publisher.
// Without it `DeploymentRoutes(deployments, nil)` was published, so the Gateway
// had no target to size its admission ceiling against.
func TestPlatformAutoscalingDefaults(t *testing.T) {
	t.Run("unset stays nil", func(t *testing.T) {
		for _, key := range []string{
			"MCP_AUTOSCALING_ENABLED", "MCP_AUTOSCALING_MIN_REPLICAS", "MCP_AUTOSCALING_MAX_REPLICAS",
			"MCP_AUTOSCALING_TARGET_ACTIVE_TASKS", "MCP_AUTOSCALING_CPU_UTILIZATION",
		} {
			t.Setenv(key, "")
		}
		if spec := PlatformAutoscalingDefaults(); spec != nil {
			t.Fatalf("defaults = %+v, want nil when nothing is configured", spec)
		}
	})

	t.Run("resolved values are published", func(t *testing.T) {
		t.Setenv("MCP_AUTOSCALING_ENABLED", "true")
		t.Setenv("MCP_AUTOSCALING_MIN_REPLICAS", "2")
		t.Setenv("MCP_AUTOSCALING_MAX_REPLICAS", "9")
		t.Setenv("MCP_AUTOSCALING_TARGET_ACTIVE_TASKS", "7")
		t.Setenv("MCP_AUTOSCALING_CPU_UTILIZATION", "80")

		spec := PlatformAutoscalingDefaults()
		if spec == nil {
			t.Fatal("defaults = nil, want the configured policy")
		}
		if !spec.Enabled || spec.MinReplicas != 2 || spec.MaxReplicas != 9 ||
			spec.TargetActiveTasksPerReplica != 7 || spec.CPUUtilization != 80 {
			t.Fatalf("defaults = %+v", spec)
		}
	})
}

// TestEffectiveAutoscaling pins the manifest-over-platform-defaults resolution.
func TestEffectiveAutoscaling(t *testing.T) {
	enabled := true
	minTwo := 2
	maxThree := 3
	targetNine := 9.0
	cpuSeventy := 70.0
	cpuOverHundred := 150.0

	t.Run("off by default", func(t *testing.T) {
		if policy := effectiveAutoscaling(contracts.McpRuntimeSpec{}, nil); policy != nil {
			t.Fatalf("expected no policy, got %+v", policy)
		}
	})

	t.Run("platform default enables it", func(t *testing.T) {
		policy := effectiveAutoscaling(contracts.McpRuntimeSpec{}, &autoscalingDefaults{Enabled: &enabled})
		if policy == nil {
			t.Fatal("expected a policy")
		}
		if policy.MinReplicas != contracts.MCPAutoscalingDefaults().MinReplicas ||
			policy.MaxReplicas != contracts.MCPAutoscalingDefaults().MaxReplicas ||
			policy.TargetActiveTasksPerReplica != contracts.MCPAutoscalingDefaults().TargetActiveTasksPerReplica {
			t.Fatalf("unexpected defaults: %+v", policy)
		}
		if policy.CPUUtilization != nil {
			t.Fatalf("cpuUtilization must be opt-in, got %v", *policy.CPUUtilization)
		}
	})

	t.Run("manifest wins over defaults", func(t *testing.T) {
		spec := contracts.McpRuntimeSpec{Autoscaling: &contracts.McpAutoscalingSpec{
			Enabled:                     true,
			MinReplicas:                 minTwo,
			MaxReplicas:                 maxThree,
			TargetActiveTasksPerReplica: targetNine,
			CPUUtilization:              cpuSeventy,
		}}
		policy := effectiveAutoscaling(spec, &autoscalingDefaults{MinReplicas: testIntPointer(8), MaxReplicas: testIntPointer(20)})
		if policy == nil {
			t.Fatal("expected a policy")
		}
		if policy.MinReplicas != minTwo || policy.MaxReplicas != maxThree || policy.TargetActiveTasksPerReplica != targetNine {
			t.Fatalf("manifest values did not win: %+v", policy)
		}
		if policy.CPUUtilization == nil || *policy.CPUUtilization != cpuSeventy {
			t.Fatalf("cpuUtilization = %v, want %v", policy.CPUUtilization, cpuSeventy)
		}
	})

	t.Run("floor above ceiling is clamped", func(t *testing.T) {
		spec := contracts.McpRuntimeSpec{Autoscaling: &contracts.McpAutoscalingSpec{
			Enabled:     true,
			MinReplicas: 5,
			MaxReplicas: 2,
		}}
		policy := effectiveAutoscaling(spec, nil)
		if policy == nil {
			t.Fatal("expected a policy")
		}
		if policy.MaxReplicas != policy.MinReplicas {
			t.Fatalf("maxReplicas = %d, want %d", policy.MaxReplicas, policy.MinReplicas)
		}
	})

	t.Run("out of range cpu utilization is dropped", func(t *testing.T) {
		spec := contracts.McpRuntimeSpec{Autoscaling: &contracts.McpAutoscalingSpec{Enabled: true}}
		policy := effectiveAutoscaling(spec, &autoscalingDefaults{CPUUtilization: &cpuOverHundred})
		if policy == nil {
			t.Fatal("expected a policy")
		}
		if policy.CPUUtilization != nil {
			t.Fatalf("cpuUtilization = %v, want nil", *policy.CPUUtilization)
		}
	})
}

// TestDeploymentReplicas pins the starting replica count: the HPA's floor when
// autoscaling is on, otherwise the declared count, the platform default, or 1.
func TestDeploymentReplicas(t *testing.T) {
	enabled := true
	cases := []struct {
		name     string
		spec     contracts.McpRuntimeSpec
		defaults *autoscalingDefaults
		platform *int
		want     int
	}{
		{name: "nothing declared", spec: contracts.McpRuntimeSpec{}, want: 1},
		{name: "declared replicas", spec: contracts.McpRuntimeSpec{Replicas: 4}, want: 4},
		{name: "platform default", spec: contracts.McpRuntimeSpec{}, platform: testIntPointer(3), want: 3},
		{name: "declared wins over platform default", spec: contracts.McpRuntimeSpec{Replicas: 2}, platform: testIntPointer(7), want: 2},
		{
			name:     "autoscaling starts at the floor",
			spec:     contracts.McpRuntimeSpec{Replicas: 9, Autoscaling: &contracts.McpAutoscalingSpec{Enabled: true, MinReplicas: 2, MaxReplicas: 6}},
			defaults: &autoscalingDefaults{Enabled: &enabled},
			want:     2,
		},
		{name: "zero platform default is ignored", spec: contracts.McpRuntimeSpec{}, platform: testIntPointer(0), want: 1},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := deploymentReplicas(testCase.spec, testCase.defaults, testCase.platform); got != testCase.want {
				t.Fatalf("deploymentReplicas() = %d, want %d", got, testCase.want)
			}
		})
	}
}
