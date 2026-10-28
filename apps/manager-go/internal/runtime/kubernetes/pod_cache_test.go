package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	clientset "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
)

type topologyCacheStarter interface {
	StartPodCache(context.Context) (<-chan struct{}, func(), error)
}

func startTestPodCache(t *testing.T, driver *Driver) <-chan struct{} {
	t.Helper()
	starter, ok := any(driver).(topologyCacheStarter)
	if !ok {
		t.Fatal("Kubernetes topology has no shared List/Watch cache")
	}
	changes, stop, err := starter.StartPodCache(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return changes
}

func cachedPod(t *testing.T, client *fake.Clientset, name, id string) *corev1.Pod {
	t.Helper()
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "test", Labels: map[string]string{instanceLabel: id}},
		Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.0.0.1", Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
	pod, err := client.CoreV1().Pods("test").Create(t.Context(), pod, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return pod
}

func awaitCachedPods(t *testing.T, driver *Driver, id string, count int) []contracts.DeploymentPod {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		pods, err := driver.ListPods(ctx, id, contracts.McpRuntimeSpec{Port: 8080})
		if err == nil && len(pods) == count {
			return pods
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("cached pods %s: count=%d, err=%v; want %d", id, len(pods), err, count)
		}
	}
}

func TestPodCacheSharesListWatchAndTracksTopology(t *testing.T) {
	client := fake.NewClientset()
	alpha := cachedPod(t, client, "alpha-1", "alpha")
	cachedPod(t, client, "beta-1", "beta")
	_, _ = client.CoreV1().Pods("other").Create(t.Context(), &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "outside", Namespace: "other"}}, metav1.CreateOptions{})
	var lists atomic.Int32
	client.PrependReactor("list", "pods", func(action k8stesting.Action) (bool, k8sruntime.Object, error) {
		list := action.(k8stesting.ListAction)
		if action.GetNamespace() != "test" || list.GetListRestrictions().Labels.String() != instanceLabel {
			t.Errorf("unscoped watch cache request: namespace=%q labels=%q", action.GetNamespace(), list.GetListRestrictions().Labels)
		}
		lists.Add(1)
		return false, nil, nil
	})
	driver := &Driver{namespace: "test", client: client}
	changes := startTestPodCache(t, driver)
	awaitCachedPods(t, driver, "alpha", 1)
	for range 5 {
		awaitCachedPods(t, driver, "beta", 1)
	}
	if lists.Load() != 1 {
		t.Fatalf("per-service reads made %d API lists, want one shared list", lists.Load())
	}
	alpha.Status.PodIP = "10.0.0.2"
	if _, err := client.CoreV1().Pods("test").Update(t.Context(), alpha, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case <-changes:
		case <-deadline:
			t.Fatal("pod update was not signaled")
		}
		if pods := awaitCachedPods(t, driver, "alpha", 1); pods[0].URL == "http://10.0.0.2:8080" {
			break
		}
	}
	if err := client.CoreV1().Pods("test").Delete(t.Context(), "alpha-1", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	awaitCachedPods(t, driver, "alpha", 0)
	awaitCachedPods(t, driver, "beta", 1)
}

func TestPodCacheInitialSyncCancellationIsNotAnEmptyTopology(t *testing.T) {
	client := fake.NewClientset()
	listed := make(chan struct{}, 1)
	client.PrependReactor("list", "pods", func(k8stesting.Action) (bool, k8sruntime.Object, error) {
		select {
		case listed <- struct{}{}:
		default:
		}
		return true, nil, fmt.Errorf("API unavailable")
	})
	driver := &Driver{namespace: "test", client: client}
	startTestPodCache(t, driver)
	<-listed
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if pods, err := driver.ListPods(ctx, "alpha", contracts.McpRuntimeSpec{Port: 8080}); !errors.Is(err, context.Canceled) || pods != nil {
		t.Fatalf("unsynced cache returned authoritative topology: %+v %v", pods, err)
	}
}

func TestPodCacheKeepsLastTopologyAndReconnects(t *testing.T) {
	client := fake.NewClientset()
	cachedPod(t, client, "alpha-1", "alpha")
	first, second := watch.NewRaceFreeFake(), watch.NewRaceFreeFake()
	watches := make(chan int32, 2)
	var attempt atomic.Int32
	client.PrependWatchReactor("pods", func(k8stesting.Action) (bool, watch.Interface, error) {
		n := attempt.Add(1)
		watches <- n
		if n == 1 {
			return true, first, nil
		}
		return true, second, nil
	})
	driver := &Driver{namespace: "test", client: client}
	startTestPodCache(t, driver)
	awaitCachedPods(t, driver, "alpha", 1)
	<-watches
	first.Error(&metav1.Status{Reason: metav1.StatusReasonInternalError, Code: 500, Message: "temporarily offline"})
	first.Stop()
	if pods := awaitCachedPods(t, driver, "alpha", 1); pods[0].PodID != "alpha-1" {
		t.Fatal("disconnected watch erased the last valid replica")
	}
	select {
	case <-watches:
	case <-time.After(5 * time.Second):
		t.Fatal("watch did not reconnect")
	}
	second.Add(&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "alpha-2", Namespace: "test", Labels: map[string]string{instanceLabel: "alpha"}}, Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.0.0.2", Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}})
	awaitCachedPods(t, driver, "alpha", 2)
}

func TestPodCacheEmptyInitialSyncSignalsAndStoppedReadsRemainUnknown(t *testing.T) {
	driver := &Driver{namespace: "test", client: fake.NewClientset()}
	changes := startTestPodCache(t, driver)
	awaitCachedPods(t, driver, "alpha", 0)
	select {
	case <-changes:
	case <-time.After(5 * time.Second):
		t.Fatal("successful initial empty list did not signal stale topology cleanup")
	}
	driver.podCache.stop()
	if pods, err := driver.ListPods(t.Context(), "alpha", contracts.McpRuntimeSpec{Port: 8080}); !errors.Is(err, context.Canceled) || pods != nil {
		t.Fatalf("stopped cache returned an empty authoritative topology: %+v %v", pods, err)
	}
}

func TestPodCacheInitialListFailureRecoversWithoutRestart(t *testing.T) {
	client := fake.NewClientset()
	cachedPod(t, client, "alpha-1", "alpha")
	var offline atomic.Bool
	offline.Store(true)
	client.PrependReactor("list", "pods", func(k8stesting.Action) (bool, k8sruntime.Object, error) {
		if offline.Load() {
			return true, nil, fmt.Errorf("API unavailable")
		}
		return false, nil, nil
	})
	driver := &Driver{namespace: "test", client: client}
	startTestPodCache(t, driver)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if pods, err := driver.ListPods(ctx, "alpha", contracts.McpRuntimeSpec{Port: 8080}); !errors.Is(err, context.DeadlineExceeded) || pods != nil {
		t.Fatalf("unsynchronized listing = %+v %v", pods, err)
	}
	offline.Store(false)
	awaitCachedPods(t, driver, "alpha", 1)
}

func TestPodCacheStopCancelsInitialHTTPRequest(t *testing.T) {
	entered, canceled := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		close(canceled)
	}))
	t.Cleanup(server.Close)
	client, err := clientset.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	driver := &Driver{namespace: "test", client: client}
	_, stop, err := driver.StartPodCache(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("initial API request never started")
	}
	stopped := make(chan struct{})
	go func() { stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("cache shutdown did not join its in-flight API request")
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("API request did not receive cancellation")
	}
}
