package runtime

import "testing"

// TestKubeCredentialEnvNames pins the variable names the deployment templates
// set. The driver read MCP_IMAGE_PULL_SECRET / MCP_STORAGE_CLASS_NAME instead of
// MCP_KUBE_IMAGE_PULL_SECRET / MCP_KUBE_STORAGE_CLASS, which the removed apps/manager/src
// reads, so a private registry and a storage class configured through compose or
// Helm were silently dropped.
func TestKubeCredentialEnvNames(t *testing.T) {
	t.Run("documented names", func(t *testing.T) {
		t.Setenv("MCP_KUBE_IMAGE_PULL_SECRET", "registry-cred")
		t.Setenv("MCP_KUBE_STORAGE_CLASS", "fast-ssd")
		if got := kubeImagePullSecret(""); got != "registry-cred" {
			t.Errorf("image pull secret = %q, want registry-cred", got)
		}
		if got := kubeStorageClass(""); got != "fast-ssd" {
			t.Errorf("storage class = %q, want fast-ssd", got)
		}
	})

	t.Run("former names still work", func(t *testing.T) {
		t.Setenv("MCP_IMAGE_PULL_SECRET", "legacy-cred")
		t.Setenv("MCP_STORAGE_CLASS_NAME", "legacy-class")
		if got := kubeImagePullSecret(""); got != "legacy-cred" {
			t.Errorf("image pull secret = %q, want legacy-cred", got)
		}
		if got := kubeStorageClass(""); got != "legacy-class" {
			t.Errorf("storage class = %q, want legacy-class", got)
		}
	})

	t.Run("explicit configuration wins", func(t *testing.T) {
		t.Setenv("MCP_KUBE_IMAGE_PULL_SECRET", "from-env")
		t.Setenv("MCP_KUBE_STORAGE_CLASS", "from-env")
		if got := kubeImagePullSecret("from-config"); got != "from-config" {
			t.Errorf("image pull secret = %q, want from-config", got)
		}
		if got := kubeStorageClass("from-config"); got != "from-config" {
			t.Errorf("storage class = %q, want from-config", got)
		}
	})

	t.Run("unset is empty", func(t *testing.T) {
		t.Setenv("MCP_KUBE_IMAGE_PULL_SECRET", "")
		t.Setenv("MCP_IMAGE_PULL_SECRET", "")
		t.Setenv("MCP_KUBE_STORAGE_CLASS", "")
		t.Setenv("MCP_STORAGE_CLASS_NAME", "")
		if got := kubeImagePullSecret(""); got != "" {
			t.Errorf("image pull secret = %q, want empty", got)
		}
		if got := kubeStorageClass(""); got != "" {
			t.Errorf("storage class = %q, want empty", got)
		}
	})
}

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
