package kubernetes

import (
	"context"
	"reflect"
	"testing"

	"github.com/mcp-platform/manager/internal/runtime"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// TestKubernetesRemovePurgesPVCsByInstanceLabel pins the Kubernetes teardown: the
// default keeps the claims, and a purge selects by instance label so a PVC whose
// volume was renamed or dropped from mcp.yaml is reclaimed too — while another
// instance's claims stay untouched.
func TestKubernetesRemovePurgesPVCsByInstanceLabel(t *testing.T) {
	ctx := context.Background()
	claim := func(name, instance string) *corev1.PersistentVolumeClaim {
		return &corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ns", Labels: map[string]string{instanceLabel: instance}},
		}
	}
	client := fake.NewClientset(
		claim(runtime.VolumeName("weather", "data"), "weather"),
		// An orphan: the volume is no longer declared by any manifest.
		claim("mcp-weather-old", "weather"),
		claim("mcp-report-data", "report"),
	)
	// The generated fake has no reaction for a delete-collection action and
	// silently reports success, so the test teaches it the API server's semantics
	// (delete every object matching the selector). The reactor goes through the
	// tracker rather than the typed client: a fake client method called from
	// inside a reactor would re-enter the fake's own lock.
	gvr := corev1.SchemeGroupVersion.WithResource("persistentvolumeclaims")
	// The tracker takes the item kind and derives the list type itself.
	gvk := corev1.SchemeGroupVersion.WithKind("PersistentVolumeClaim")
	tracker := client.Tracker()
	client.PrependReactor("delete-collection", "persistentvolumeclaims", func(action k8stesting.Action) (bool, k8sruntime.Object, error) {
		collection, ok := action.(k8stesting.DeleteCollectionAction)
		if !ok {
			return false, nil, nil
		}
		listed, err := tracker.List(gvr, gvk, collection.GetNamespace())
		if err != nil {
			return true, nil, err
		}
		// The tracker's List ignores list options, so the label match that a real
		// API server performs is done here.
		selector := collection.GetListRestrictions().Labels
		for _, item := range listed.(*corev1.PersistentVolumeClaimList).Items {
			if selector != nil && !selector.Matches(labels.Set(item.Labels)) {
				continue
			}
			if err := tracker.Delete(gvr, item.Namespace, item.Name); err != nil {
				return true, nil, err
			}
		}
		return true, nil, nil
	})
	driver := &Driver{namespace: "ns", client: client}

	remaining := func() []string {
		list, err := client.CoreV1().PersistentVolumeClaims("ns").List(ctx, metav1.ListOptions{})
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		names := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			names = append(names, item.Name)
		}
		return names
	}

	if err := driver.Remove(ctx, "weather", runtime.RemoveOptions{}); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if names := remaining(); len(names) != 3 {
		t.Fatalf("a plain remove deleted storage: %v", names)
	}

	if err := driver.Remove(ctx, "weather", runtime.RemoveOptions{PurgeStorage: true}); err != nil {
		t.Fatalf("Remove(purge) error = %v", err)
	}
	names := remaining()
	if !reflect.DeepEqual(names, []string{"mcp-report-data"}) {
		t.Fatalf("remaining claims = %v, want only the other instance's", names)
	}
}
