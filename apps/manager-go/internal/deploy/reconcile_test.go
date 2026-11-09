package deploy

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/runtime"
)

type observationDriver struct {
	*dmFakeDriver
	observe  func(context.Context, string, contracts.McpRuntimeSpec) (runtime.Observation, error)
	listPods func(context.Context, string, contracts.McpRuntimeSpec) ([]contracts.DeploymentPod, error)
}

func (d *observationDriver) Observe(ctx context.Context, id string, spec contracts.McpRuntimeSpec) (runtime.Observation, error) {
	return d.observe(ctx, id, spec)
}
func (d *observationDriver) ListPods(ctx context.Context, id string, spec contracts.McpRuntimeSpec) ([]contracts.DeploymentPod, error) {
	if d.listPods != nil {
		return d.listPods(ctx, id, spec)
	}
	return d.dmFakeDriver.ListPods(ctx, id, spec)
}
func observeTestManager(t *testing.T, driver runtime.Driver) *Manager {
	t.Helper()
	m := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
	if _, err := m.Deploy(t.Context(), Request{RepoID: "repo", McpID: "weather", Tag: "v1"}); err != nil {
		t.Fatal(err)
	}
	return m
}
func deploymentRecord(t *testing.T, m *Manager) *contracts.Deployment {
	t.Helper()
	d, err := m.Get(t.Context(), "weather")
	if err != nil || d == nil {
		t.Fatalf("deployment = %v, %v", d, err)
	}
	return d
}

func TestReconcileUnknownPreservesRouteAndRecoveryRestoresIdentity(t *testing.T) {
	oldPod := contracts.DeploymentPod{PodID: "old", URL: "http://10.0.0.2:8000", Status: contracts.PodStatusReady}
	observed := runtime.Observation{Status: runtime.StatusHealthy, ContainerID: "old", InternalURL: oldPod.URL + "/mcp", Pods: []contracts.DeploymentPod{oldPod}}
	var failure error
	driver := &observationDriver{dmFakeDriver: &dmFakeDriver{deployResult: runtime.DeployResult{ContainerID: observed.ContainerID, InternalURL: observed.InternalURL}}}
	driver.observe = func(context.Context, string, contracts.McpRuntimeSpec) (runtime.Observation, error) {
		return observed, failure
	}
	m := observeTestManager(t, driver)
	if err := m.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	before := deploymentRecord(t, m)
	failure = errors.New("API timeout")
	// Even a status value of missing is unknown when accompanied by an error.
	observed = runtime.Observation{Status: runtime.StatusMissing}
	if err := m.Reconcile(t.Context()); !errors.Is(err, failure) {
		t.Fatalf("error = %v", err)
	}
	unknown := deploymentRecord(t, m)
	if unknown.State != before.State || unknown.InternalURL != before.InternalURL || unknown.ContainerID != before.ContainerID || !reflect.DeepEqual(unknown.Pods, before.Pods) {
		t.Fatalf("unknown observation changed routing: %+v", unknown)
	}
	if !strings.Contains(unknown.Error, "API timeout") {
		t.Fatalf("observation failure is invisible: %+v", unknown)
	}
	// Authoritative NotFound clears identity and replica topology together.
	failure = nil
	if err := m.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	missing := deploymentRecord(t, m)
	if missing.State != contracts.DeploymentError || missing.InternalURL != "" || missing.ContainerID != "" || len(missing.Pods) != 0 {
		t.Fatalf("missing instance retained route: %+v", missing)
	}
	observed = runtime.Observation{Status: runtime.StatusHealthy, ContainerID: "new", InternalURL: "http://10.0.0.3:8000/mcp", Pods: []contracts.DeploymentPod{{PodID: "new", URL: "http://10.0.0.3:8000", Status: contracts.PodStatusReady}}}
	if err := m.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	recovered := deploymentRecord(t, m)
	if recovered.State != contracts.DeploymentHealthy || recovered.InternalURL != observed.InternalURL || recovered.ContainerID != observed.ContainerID || !reflect.DeepEqual(recovered.Pods, observed.Pods) || recovered.Error != "" {
		t.Fatalf("identity did not recover: %+v", recovered)
	}
}

func TestReconcileDoesNotPublishPreviousRuntimeAfterFailedReplacement(t *testing.T) {
	driver := &observationDriver{dmFakeDriver: &dmFakeDriver{deployResult: runtime.DeployResult{
		ContainerID: "old", InternalURL: "http://old/mcp",
	}}}
	m := observeTestManager(t, driver)
	driver.deployErr = errors.New("image pull failed")
	failed, err := m.Deploy(t.Context(), Request{RepoID: "repo", McpID: "weather", Tag: "v2"})
	if err != nil || failed.State != contracts.DeploymentError {
		t.Fatalf("failed replacement = %+v, %v", failed, err)
	}
	driver.observe = func(context.Context, string, contracts.McpRuntimeSpec) (runtime.Observation, error) {
		return runtime.Observation{
			Status: runtime.StatusHealthy, ContainerID: "old", InternalURL: "http://old/mcp",
			Image: "registry.local/weather:v1",
		}, nil
	}
	if err := m.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	current := deploymentRecord(t, m)
	if current.State != contracts.DeploymentError || current.InternalURL != "" || current.Error != failed.Error {
		t.Fatalf("old runtime was adopted or hid the deployment failure: %+v", current)
	}
}

func TestRefreshPodsDistinguishesEmptyFromFailedRead(t *testing.T) {
	driver := &dmFakeDriver{deployResult: runtime.DeployResult{InternalURL: "http://old/mcp"}, pods: []contracts.DeploymentPod{{PodID: "old", URL: "http://old", Status: contracts.PodStatusReady}}}
	m := observeTestManager(t, driver)
	if changed, err := m.RefreshPodsForced(t.Context()); err != nil || !changed {
		t.Fatalf("initial = %t, %v", changed, err)
	}
	driver.podsErr = errors.New("API unavailable")
	driver.pods = nil
	if changed, err := m.RefreshPodsForced(t.Context()); err != nil || changed {
		t.Fatalf("failed = %t, %v", changed, err)
	}
	if len(deploymentRecord(t, m).Pods) != 1 {
		t.Fatal("failed read cleared last-known-good replicas")
	}
	driver.podsErr = nil
	if changed, err := m.RefreshPodsForced(t.Context()); err != nil || !changed {
		t.Fatalf("empty = %t, %v", changed, err)
	}
	if len(deploymentRecord(t, m).Pods) != 0 {
		t.Fatal("successful empty read retained stale replicas")
	}
}

func TestStaleObservationCannotOverwriteConcurrentOperation(t *testing.T) {
	for _, topology := range []bool{false, true} {
		for _, operation := range []string{"deploy", "retry", "rollback", "remove", "forget"} {
			t.Run(operation+map[bool]string{false: "/status", true: "/pods"}[topology], func(t *testing.T) {
				started, release := make(chan struct{}), make(chan struct{})
				driver := &observationDriver{dmFakeDriver: &dmFakeDriver{deployResult: runtime.DeployResult{ContainerID: "live", InternalURL: "http://live/mcp"}}}
				driver.observe = func(context.Context, string, contracts.McpRuntimeSpec) (runtime.Observation, error) {
					close(started)
					<-release
					return runtime.Observation{Status: runtime.StatusMissing}, nil
				}
				driver.listPods = func(context.Context, string, contracts.McpRuntimeSpec) ([]contracts.DeploymentPod, error) {
					close(started)
					<-release
					return []contracts.DeploymentPod{{PodID: "stale", URL: "http://stale", Status: contracts.PodStatusReady}}, nil
				}
				m := observeTestManager(t, driver)
				// A second revision makes rollback substantive.
				if _, err := m.Deploy(t.Context(), Request{RepoID: "repo", McpID: "weather", Tag: "v2"}); err != nil {
					t.Fatal(err)
				}
				done := make(chan error, 1)
				go func() {
					if topology {
						_, err := m.RefreshPodsForced(t.Context())
						done <- err
					} else {
						done <- m.Reconcile(t.Context())
					}
				}()
				select {
				case <-started:
				case <-time.After(time.Second):
					t.Fatal("observation did not begin")
				}
				var err error
				switch operation {
				case "deploy":
					_, err = m.Deploy(t.Context(), Request{RepoID: "repo", McpID: "weather", Tag: "v3"})
				case "retry":
					_, err = m.Retry(t.Context(), "weather")
				case "rollback":
					_, err = m.Rollback(t.Context(), "weather")
				case "remove":
					_, err = m.Remove(t.Context(), "weather", false)
				case "forget":
					_, err = m.Forget(t.Context(), "weather", false)
				}
				if err != nil {
					close(release)
					t.Fatal(err)
				}
				expected := m.store.Get()
				close(release)
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				if actual := m.store.Get(); !reflect.DeepEqual(actual, expected) {
					t.Fatalf("stale observation overwrote %s: got %+v, want %+v", operation, actual, expected)
				}
			})
		}
	}
}

func TestObservationsSkipActiveOperations(t *testing.T) {
	driver := &observationDriver{dmFakeDriver: &dmFakeDriver{deployResult: runtime.DeployResult{InternalURL: "http://live/mcp"}}}
	driver.observe = func(context.Context, string, contracts.McpRuntimeSpec) (runtime.Observation, error) {
		t.Error("observed active operation")
		return runtime.Observation{}, nil
	}
	driver.listPods = func(context.Context, string, contracts.McpRuntimeSpec) ([]contracts.DeploymentPod, error) {
		t.Error("listed active operation")
		return nil, nil
	}
	m := observeTestManager(t, driver)
	if err := m.runExclusive(t.Context(), "weather", func() error {
		if err := m.Reconcile(t.Context()); err != nil {
			return err
		}
		_, err := m.RefreshPodsForced(t.Context())
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestNewerObservationWins(t *testing.T) {
	m := observeTestManager(t, &dmFakeDriver{deployResult: runtime.DeployResult{InternalURL: "http://live/mcp"}})
	_, old, ok, err := m.beginObservation(t.Context(), "weather")
	if err != nil || !ok {
		t.Fatal("no old observation", err)
	}
	_, newer, ok, err := m.beginObservation(t.Context(), "weather")
	if err != nil || !ok {
		t.Fatal("no new observation", err)
	}
	if applied, err := m.commitObservation(t.Context(), "weather", newer, func(d *contracts.Deployment) { d.InternalURL = "http://new/mcp" }); err != nil || !applied {
		t.Fatalf("newer = %t, %v", applied, err)
	}
	if applied, err := m.commitObservation(t.Context(), "weather", old, func(d *contracts.Deployment) { d.InternalURL = "http://old/mcp" }); err != nil || applied {
		t.Fatalf("old = %t, %v", applied, err)
	}
	if d := deploymentRecord(t, m); d.InternalURL != "http://new/mcp" {
		t.Fatalf("stale URL = %s", d.InternalURL)
	}
}
