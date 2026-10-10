package runtime

import (
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// TestToKubernetesMemory pins the Docker → Kubernetes memory translation.
//
// This is the translation the TypeScript driver documents as load-bearing:
// emitting a bare "512m" would set the Pod memory limit to 1 byte and kill every
// rollout, so the Docker binary suffix must become a Kubernetes binary suffix.
func TestToKubernetesMemory(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{input: "512m", want: "512Mi"},
		{input: "2g", want: "2Gi"},
		{input: "512mb", want: "512Mi"},
		{input: "1k", want: "1Ki"},
		{input: "1t", want: "1Ti"},
		{input: "1.5g", want: "1610612736"},
		{input: "1024", want: "1024"},
		// Already-Kubernetes quantities pass through untouched…
		{input: "512Mi", want: "512Mi"},
		{input: "129e6", want: "129e6"},
		{input: " 256Mi ", want: "256Mi"},
		// …but the Docker pattern is case-insensitive, so a bare "1G" is read as
		// the Docker binary suffix and becomes "1Gi" (the TypeScript behaves the
		// same way). A Kubernetes-style value must carry its "i" to survive.
		{input: "1G", want: "1Gi"},
		// A signed quantity is not Docker syntax, so it is passed through for the
		// API server to reject rather than being silently rewritten.
		{input: "-5m", want: "-5m"},
	}
	for _, testCase := range cases {
		t.Run(testCase.input, func(t *testing.T) {
			got, err := toKubernetesMemory(testCase.input)
			if err != nil {
				t.Fatalf("toKubernetesMemory(%q) returned error: %v", testCase.input, err)
			}
			if got != testCase.want {
				t.Fatalf("toKubernetesMemory(%q) = %q, want %q", testCase.input, got, testCase.want)
			}
		})
	}
}

// TestToKubernetesMemoryRejects covers the values that must fail loudly instead
// of being emitted verbatim.
func TestToKubernetesMemoryRejects(t *testing.T) {
	for _, input := range []string{"", "abc", "0", "0m", "512 megabytes"} {
		t.Run(input, func(t *testing.T) {
			if got, err := toKubernetesMemory(input); err == nil {
				t.Fatalf("toKubernetesMemory(%q) = %q, want an error", input, got)
			}
		})
	}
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

// TestReplaceRuntimeValues pins the ${PORT}/${PLUGIN_ROOT} substitution and the
// forced `--port` value.
func TestReplaceRuntimeValues(t *testing.T) {
	got := replaceRuntimeValues([]string{"python", "server.py", "--port", "0", "--root", "${PLUGIN_ROOT}"}, "/srv/app", 4321)
	want := []string{"python", "server.py", "--port", "4321", "--root", "/srv/app"}
	if !equalStrings(got, want) {
		t.Fatalf("replaceRuntimeValues() = %#v, want %#v", got, want)
	}
	got = replaceRuntimeValues([]string{"node", "index.js", "--listen=${PORT}"}, "/srv/app", 8080)
	want = []string{"node", "index.js", "--listen=8080"}
	if !equalStrings(got, want) {
		t.Fatalf("replaceRuntimeValues() = %#v, want %#v", got, want)
	}
}

// TestBuildTags 已随构建执行器一起移到 build_executor_test.go（并补了空白 tag
// 的用例）。

// TestParseDigest pins that the *last* digest in build output wins: buildx
// prints intermediate digests before the pushed one.
func TestParseDigest(t *testing.T) {
	first := "sha256:" + strings.Repeat("a", 64)
	last := "sha256:" + strings.Repeat("b", 64)
	if got := parseDigest("writing image " + first + "\npushing manifest " + last + "\n"); got != last {
		t.Fatalf("parseDigest() = %q, want %q", got, last)
	}
	if got := parseDigest("no digest here"); got != "" {
		t.Fatalf("parseDigest() = %q, want empty", got)
	}
	if got := parseDigest("sha256:short"); got != "" {
		t.Fatalf("parseDigest() = %q, want empty", got)
	}
}

// TestBuildkitNodeStatuses / assertBuildkitReachable 已随 buildx 一起删除：
// reachability 现在由 gateway 的 Info 往返证明，不再解析 `buildx inspect` 的
// 文本（那段文本会打印 `Status: inactive` 却退出 0）。状态详情的构造与不可连接
// 时的上报改由 build_executor_test.go 覆盖。

// TestLineBufferAndWriter pins the bounded, non-blocking output capture.
func TestLineBufferAndWriter(t *testing.T) {
	buffer := newLineBuffer(3)
	writer := newLineWriter(buffer)
	if _, err := writer.Write([]byte("hello\nwor")); err != nil {
		t.Fatalf("Write() = %v", err)
	}
	if _, err := writer.Write([]byte("ld\n\nthird\nfourth\n")); err != nil {
		t.Fatalf("Write() = %v", err)
	}
	// Four lines were produced ("hello", "world", "third", "fourth") and a blank
	// one was dropped; a capacity of 3 retains only the newest three.
	if got := buffer.tail(10); !equalStrings(got, []string{"world", "third", "fourth"}) {
		t.Fatalf("tail() = %#v, want the three newest lines", got)
	}
	if got := buffer.tail(2); !equalStrings(got, []string{"third", "fourth"}) {
		t.Fatalf("tail(2) = %#v", got)
	}
	if got := buffer.tail(0); len(got) != 3 {
		t.Fatalf("tail(0) = %#v, want every retained line", got)
	}
}

// TestBuildLogWriter 已随 dockerBuildExecutor 的 CLI 接缝删除：逐行转发与
// String() 累积这两个断言移到了 build_executor_test.go 的 buildLogPump 用例。

// TestPodsFromPodItems pins the replica filtering: a Ready/Running Pod is
// "ready", a terminating Pod with an IP is "draining", and a starting Pod is
// omitted. The result is sorted so two snapshots of the same topology match.
func TestPodsFromPodItems(t *testing.T) {
	readyCondition := []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
	notReadyCondition := []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionFalse}}
	deletionTime := metav1.Now()
	items := []corev1.Pod{
		{
			ObjectMeta: metav1.ObjectMeta{Name: "mcp-b"},
			Status:     corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.0.0.2", Conditions: readyCondition},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "mcp-a"},
			Status:     corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.0.0.1", Conditions: readyCondition},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "mcp-c", DeletionTimestamp: &deletionTime},
			Status:     corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.0.0.3"},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "mcp-starting"},
			Status:     corev1.PodStatus{Phase: corev1.PodPending, PodIP: "10.0.0.4", Conditions: notReadyCondition},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "mcp-no-ip"},
			Status:     corev1.PodStatus{Phase: corev1.PodRunning, Conditions: readyCondition},
		},
	}
	pods := podsFromPodItems(items, 8080)
	if len(pods) != 3 {
		t.Fatalf("podsFromPodItems() returned %d pods, want 3: %#v", len(pods), pods)
	}
	if pods[0].PodID != "mcp-a" || pods[1].PodID != "mcp-b" || pods[2].PodID != "mcp-c" {
		t.Fatalf("pods are not sorted by id: %#v", pods)
	}
	if pods[0].URL != "http://10.0.0.1:8080" || pods[0].Status != contracts.PodStatusReady {
		t.Fatalf("unexpected ready pod: %#v", pods[0])
	}
	if pods[2].Status != contracts.PodStatusDraining {
		t.Fatalf("terminating pod status = %q, want draining", pods[2].Status)
	}
}

func testIntPointer(value int) *int { return &value }
