package kubernetes

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/runtime"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func completeKubernetesDeployment() *appsv1.Deployment {
	replicas := int32(2)
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "mcp-weather", Namespace: "test", UID: "instance", Generation: 7},
		Spec:       appsv1.DeploymentSpec{Replicas: &replicas, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{configRevisionAnnotation: "revision"}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "mcp", Image: "image:new"}}}}},
		Status:     appsv1.DeploymentStatus{ObservedGeneration: 7, UpdatedReplicas: 2, Replicas: 2, ReadyReplicas: 2, AvailableReplicas: 2, Conditions: []appsv1.DeploymentCondition{{Type: appsv1.DeploymentAvailable, Status: corev1.ConditionTrue}}},
	}
}

func TestRolloutCompleteRequiresAllNewReplicas(t *testing.T) {
	for _, tc := range []struct {
		name     string
		change   func(*appsv1.Deployment)
		complete bool
	}{
		{"complete", func(*appsv1.Deployment) {}, true},
		{"old replicas available", func(d *appsv1.Deployment) { d.Status.UpdatedReplicas = 0 }, false},
		{"new replicas unready", func(d *appsv1.Deployment) { d.Status.ReadyReplicas = 1 }, false},
		{"minimum availability", func(d *appsv1.Deployment) { d.Status.AvailableReplicas = 1 }, false},
		{"old replicas remain", func(d *appsv1.Deployment) { d.Status.Replicas = 3 }, false},
		{"old replicas terminating", func(d *appsv1.Deployment) { terminating := int32(1); d.Status.TerminatingReplicas = &terminating }, false},
		{"generation unobserved", func(d *appsv1.Deployment) { d.Status.ObservedGeneration = 6 }, false},
		{"paused", func(d *appsv1.Deployment) { d.Spec.Paused = true }, false},
		{"zero", func(d *appsv1.Deployment) {
			*d.Spec.Replicas = 0
			d.Status = appsv1.DeploymentStatus{ObservedGeneration: 7}
		}, true},
		{"zero still terminating", func(d *appsv1.Deployment) {
			*d.Spec.Replicas = 0
			d.Status = appsv1.DeploymentStatus{ObservedGeneration: 7, Replicas: 1}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := completeKubernetesDeployment()
			tc.change(d)
			if got := rolloutComplete(d); got != tc.complete {
				t.Fatalf("complete = %t, want %t", got, tc.complete)
			}
		})
	}
}

func TestWaitForRolloutTargetsAppliedGeneration(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*appsv1.Deployment)
		want   string
	}{
		{"new replicas ready", func(*appsv1.Deployment) {}, ""},
		{"old available", func(d *appsv1.Deployment) { d.Status.UpdatedReplicas = 0 }, "timed out"},
		{"superseded generation", func(d *appsv1.Deployment) {
			d.Generation++
			d.Status.ObservedGeneration++
			d.Spec.Template.Spec.Containers[0].Image = "image:other"
		}, "superseded"},
		{"HPA scaled same template", func(d *appsv1.Deployment) {
			d.Generation++
			d.Status.ObservedGeneration++
			*d.Spec.Replicas = 3
			d.Status.Replicas = 3
			d.Status.UpdatedReplicas = 3
			d.Status.ReadyReplicas = 3
			d.Status.AvailableReplicas = 3
		}, ""},
		{"HPA scale still pending", func(d *appsv1.Deployment) { d.Generation++; *d.Spec.Replicas = 3 }, "timed out"},
		{"recreated object", func(d *appsv1.Deployment) { d.UID = "replacement" }, "superseded"},
		{"different revision", func(d *appsv1.Deployment) { d.Spec.Template.Annotations[configRevisionAnnotation] = "other" }, "superseded"},
		{"paused", func(d *appsv1.Deployment) { d.Spec.Paused = true }, "paused"},
		{"deadline", func(d *appsv1.Deployment) {
			d.Status.Conditions = append(d.Status.Conditions, appsv1.DeploymentCondition{Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse, Reason: "ProgressDeadlineExceeded", Message: "readiness never passed"})
		}, "readiness never passed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := completeKubernetesDeployment()
			live := target.DeepCopy()
			tc.change(live)
			client := fake.NewClientset(live)
			driver := &Driver{rolloutTimeout: 15 * time.Millisecond}
			err := driver.waitForRollout(t.Context(), client, target, nil)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %s", err, tc.want)
			}
		})
	}
}

func TestKubernetesResumeDoesNotAcceptOldAvailableReplicas(t *testing.T) {
	for _, complete := range []bool{false, true} {
		t.Run(map[bool]string{false: "partial", true: "complete"}[complete], func(t *testing.T) {
			live := completeKubernetesDeployment()
			if !complete {
				live.Status.UpdatedReplicas = 0
			}
			client := fake.NewClientset(live)
			applied := false
			cause := errors.New("reapply reached")
			client.PrependReactor("update", "deployments", func(k8stesting.Action) (bool, k8sruntime.Object, error) { applied = true; return true, nil, cause })
			driver := &Driver{namespace: "test", client: client, rolloutTimeout: time.Millisecond}
			result, err := driver.Deploy(t.Context(), runtime.DeployInput{ID: "weather", Image: "image:new", ConfigRevision: "revision", Resume: true, Runtime: contracts.McpRuntimeSpec{Port: 8080}})
			if complete {
				if err != nil || applied || result.InternalURL == "" {
					t.Fatalf("complete resume = %+v, %v, applied %t", result, err, applied)
				}
			} else if !errors.Is(err, cause) || !applied {
				t.Fatalf("partial resume did not reapply: %+v, %v", result, err)
			}
		})
	}
}

func TestKubernetesObserveDistinguishesMissingUnknownAndEmptyPods(t *testing.T) {
	deployment := completeKubernetesDeployment()
	deployment.Spec.Template.Spec.Containers = []corev1.Container{{Name: "mcp", Image: "registry.local/weather:v1"}}
	deployment.Spec.Template.Annotations = map[string]string{configRevisionAnnotation: "revision-v1"}
	client := fake.NewClientset(deployment)
	driver := &Driver{namespace: "test", client: client}
	observed, err := driver.Observe(t.Context(), "weather", contracts.McpRuntimeSpec{Port: 8080})
	if err != nil || observed.Status != runtime.StatusHealthy || observed.InternalURL != "http://mcp-weather.test.svc:8080/mcp" || len(observed.Pods) != 0 {
		t.Fatalf("empty = %+v, %v", observed, err)
	}
	if observed.Image != "registry.local/weather:v1" || observed.ConfigRevision != "revision-v1" {
		t.Fatalf("observed runtime identity = %+v", observed)
	}
	cause := errors.New("API timeout")
	client.PrependReactor("list", "pods", func(k8stesting.Action) (bool, k8sruntime.Object, error) { return true, nil, cause })
	if _, err := driver.Observe(t.Context(), "weather", contracts.McpRuntimeSpec{Port: 8080}); !errors.Is(err, cause) {
		t.Fatalf("unknown pods = %v", err)
	}
	if _, err := driver.ListPods(t.Context(), "weather", contracts.McpRuntimeSpec{Port: 8080}); !errors.Is(err, cause) {
		t.Fatalf("list pods swallowed error = %v", err)
	}
	observed, err = driver.Observe(t.Context(), "absent", contracts.McpRuntimeSpec{Port: 8080})
	if err != nil || observed.Status != runtime.StatusMissing {
		t.Fatalf("missing = %+v, %v", observed, err)
	}
}

func TestReplicaURLsSupportIPv4AndIPv6(t *testing.T) {
	for _, tc := range []struct{ ip, want string }{{"10.0.0.1", "http://10.0.0.1:8080"}, {"fd00::1", "http://[fd00::1]:8080"}} {
		t.Run(tc.ip, func(t *testing.T) {
			pods := podsFromPodItems([]corev1.Pod{{ObjectMeta: metav1.ObjectMeta{Name: "pod"}, Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: tc.ip, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}}, 8080)
			if len(pods) != 1 || pods[0].URL != tc.want {
				t.Fatalf("replica URL = %+v, want %s", pods, tc.want)
			}
		})
	}
}

func TestKubernetesApplyCapturesResponseGeneration(t *testing.T) {
	objects := kubernetesApplyFixture(t, "image:new")
	client := fake.NewClientset()
	client.PrependReactor("create", "deployments", func(action k8stesting.Action) (bool, k8sruntime.Object, error) {
		applied := action.(k8stesting.CreateAction).GetObject().(*appsv1.Deployment).DeepCopy()
		applied.Generation = 23
		applied.UID = "created"
		return true, applied, nil
	})
	if err := applyObjects(t.Context(), client, objects); err != nil {
		t.Fatal(err)
	}
	if objects.deployment.Generation != 23 || objects.deployment.UID != "created" {
		t.Fatalf("lost applied identity: %+v", objects.deployment.ObjectMeta)
	}
}

func TestRolloutWaitHonorsCancellationAndAPITimeBudget(t *testing.T) {
	target := completeKubernetesDeployment()
	target.Status.UpdatedReplicas = 0
	client := fake.NewClientset(target)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	driver := &Driver{rolloutTimeout: time.Hour}
	if err := driver.waitForRollout(ctx, client, target, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel = %v", err)
	}
}

func TestKubernetesResumeReadFailureDoesNotMutate(t *testing.T) {
	client := fake.NewClientset()
	cause := errors.New("apiserver unavailable")
	client.PrependReactor("get", "deployments", func(k8stesting.Action) (bool, k8sruntime.Object, error) { return true, nil, cause })
	driver := &Driver{namespace: "test", client: client}
	_, err := driver.Deploy(t.Context(), runtime.DeployInput{ID: "weather", Image: "image:new", Resume: true, Runtime: contracts.McpRuntimeSpec{Port: 8080}})
	if !errors.Is(err, cause) {
		t.Fatalf("resume error = %v", err)
	}
	for _, action := range client.Actions() {
		if action.GetVerb() != "get" {
			t.Fatalf("mutated after failed read: %s %s", action.GetVerb(), action.GetResource().Resource)
		}
	}
}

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
