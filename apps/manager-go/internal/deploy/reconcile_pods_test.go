package deploy

import (
	"context"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/runtime"
)

func TestSameDeploymentPodsIgnoresOrder(t *testing.T) {
	first := contracts.DeploymentPod{PodID: "a", URL: "http://10.0.0.1:8000", Status: contracts.PodStatusReady}
	second := contracts.DeploymentPod{PodID: "b", URL: "http://10.0.0.2:8000", Status: contracts.PodStatusReady}

	if !sameDeploymentPods(nil, nil) {
		t.Error("nil pods should compare equal")
	}
	if !sameDeploymentPods([]contracts.DeploymentPod{first, second}, []contracts.DeploymentPod{second, first}) {
		t.Error("reordered pods should compare equal")
	}
	if sameDeploymentPods([]contracts.DeploymentPod{first, second}, nil) {
		t.Error("a shorter list should not compare equal")
	}
	if sameDeploymentPods([]contracts.DeploymentPod{first, second}, []contracts.DeploymentPod{first}) {
		t.Error("a different length should not compare equal")
	}
	draining := second
	draining.Status = contracts.PodStatusDraining
	if sameDeploymentPods([]contracts.DeploymentPod{first, second}, []contracts.DeploymentPod{first, draining}) {
		t.Error("a changed pod status should not compare equal")
	}
}

func TestDeploymentManagerRefreshPodsIgnoresReordering(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{deployResult: runtime.DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)

	if _, err := manager.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy() error = %v", err)
	}

	first := contracts.DeploymentPod{PodID: "pod-a", URL: "http://10.0.0.1:8000", Status: contracts.PodStatusReady}
	second := contracts.DeploymentPod{PodID: "pod-b", URL: "http://10.0.0.2:8000", Status: contracts.PodStatusReady}
	driver.pods = []contracts.DeploymentPod{first, second}

	changed, err := manager.refreshPods(ctx, true, time.Second)
	if err != nil {
		t.Fatalf("refreshPods() error = %v", err)
	}
	if !changed {
		t.Fatal("first replica read should have changed the topology")
	}
	stored, err := manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if len(stored.Pods) != 2 {
		t.Fatalf("pods = %#v, want 2", stored.Pods)
	}
	updatedAt := stored.UpdatedAt

	// A reordered listing must not bump the snapshot revision.
	driver.pods = []contracts.DeploymentPod{second, first}
	changed, err = manager.refreshPods(ctx, true, time.Second)
	if err != nil {
		t.Fatalf("refreshPods() error = %v", err)
	}
	if changed {
		t.Fatal("a reordered replica listing must not count as a change")
	}
	stored, err = manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if stored.Pods[0].PodID != "pod-a" {
		t.Errorf("persisted pod order changed: %#v", stored.Pods)
	}
	if stored.UpdatedAt != updatedAt {
		t.Errorf("updatedAt changed on a no-op refresh: %q -> %q", updatedAt, stored.UpdatedAt)
	}

	// A genuinely new replica set is a change.
	third := contracts.DeploymentPod{PodID: "pod-c", URL: "http://10.0.0.3:8000", Status: contracts.PodStatusReady}
	driver.pods = []contracts.DeploymentPod{first, second, third}
	changed, err = manager.refreshPods(ctx, true, time.Second)
	if err != nil {
		t.Fatalf("refreshPods() error = %v", err)
	}
	if !changed {
		t.Fatal("a new replica should count as a change")
	}
	stored, err = manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if len(stored.Pods) != 3 {
		t.Fatalf("pods = %#v, want 3", stored.Pods)
	}
}

func TestDeploymentManagerRefreshPodsClearsStaleList(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{
		deployResult: runtime.DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"},
		pods:         []contracts.DeploymentPod{{PodID: "pod-a", URL: "http://10.0.0.1:8000", Status: contracts.PodStatusReady}},
	}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
	if _, err := manager.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy() error = %v", err)
	}
	if _, err := manager.refreshPods(ctx, true, time.Second); err != nil {
		t.Fatalf("refreshPods() error = %v", err)
	}
	stored, err := manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if len(stored.Pods) != 1 {
		t.Fatalf("pods = %#v, want 1", stored.Pods)
	}

	// Once the instance loses its address, the stale replica list is cleared so
	// the Gateway falls back to internalUrl.
	driver.status = runtime.StatusError
	if err := manager.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	changed, err := manager.refreshPods(ctx, true, time.Second)
	if err != nil {
		t.Fatalf("refreshPods() error = %v", err)
	}
	if changed {
		t.Fatal("reconcile already cleared the stale replica list")
	}
	stored, err = manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if len(stored.Pods) != 0 {
		t.Fatalf("pods = %#v, want cleared", stored.Pods)
	}
}

func TestDeploymentManagerRefreshPodsIsThrottled(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{
		deployResult: runtime.DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"},
		pods:         []contracts.DeploymentPod{{PodID: "pod-a", URL: "http://10.0.0.1:8000", Status: contracts.PodStatusReady}},
	}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
	if _, err := manager.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy() error = %v", err)
	}
	if err := manager.RefreshPods(ctx); err != nil {
		t.Fatalf("RefreshPods() error = %v", err)
	}
	stored, err := manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if len(stored.Pods) != 1 {
		t.Fatalf("pods = %#v, want 1", stored.Pods)
	}
	// An immediate second call is throttled: no error, no change.
	if err := manager.RefreshPods(ctx); err != nil {
		t.Fatalf("throttled RefreshPods() error = %v", err)
	}
}

// TestRefreshPodsForcedBypassesTheThrottle pins the topology tick's contract.
//
// The publish path throttles replica reads so a burst of publishes does not
// become one runtime API call each. The periodic tick exists precisely to observe
// a change no publish triggered, so a publish moments earlier must not suppress
// it — otherwise a Pod replaced by the scheduler stays invisible for a full
// interval and the Gateway keeps routing to it.
func TestRefreshPodsForcedBypassesTheThrottle(t *testing.T) {
	ctx := context.Background()
	driver := &dmFakeDriver{deployResult: runtime.DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.2:8000/mcp"}}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)

	if _, err := manager.Deploy(ctx, Request{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	driver.pods = []contracts.DeploymentPod{
		{PodID: "pod-a", URL: "http://10.0.0.1:8000", Status: contracts.PodStatusReady},
	}

	// A throttled read observes the first topology.
	if err := manager.RefreshPods(ctx); err != nil {
		t.Fatalf("RefreshPods: %v", err)
	}
	// A second throttled read immediately after is suppressed.
	if changed, err := manager.refreshPods(ctx, false, time.Hour); err != nil || changed {
		t.Fatalf("throttled refresh = %v, %v; want no change", changed, err)
	}

	// The topology moves, and the forced read sees it right away.
	driver.pods = []contracts.DeploymentPod{
		{PodID: "pod-a", URL: "http://10.0.0.1:8000", Status: contracts.PodStatusReady},
		{PodID: "pod-b", URL: "http://10.0.0.2:8000", Status: contracts.PodStatusReady},
	}
	changed, err := manager.RefreshPodsForced(ctx)
	if err != nil {
		t.Fatalf("RefreshPodsForced: %v", err)
	}
	if !changed {
		t.Fatal("a forced refresh must observe a topology change immediately")
	}
	stored, err := manager.Get(ctx, "weather")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(stored.Pods) != 2 {
		t.Fatalf("pods = %#v, want the new replica", stored.Pods)
	}
}
