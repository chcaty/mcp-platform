package deploy

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/runtime"
)

func TestRepeatedObservationsDoNotPublishChanges(t *testing.T) {
	pods := []contracts.DeploymentPod{{PodID: "one", URL: "http://one", Status: contracts.PodStatusReady}, {PodID: "two", URL: "http://two", Status: contracts.PodStatusReady}}
	observed := runtime.Observation{Status: runtime.StatusHealthy, InternalURL: "http://one/mcp", ContainerID: "container", Pods: pods}
	var failure error
	driver := &observationDriver{dmFakeDriver: &dmFakeDriver{deployResult: runtime.DeployResult{InternalURL: observed.InternalURL, ContainerID: observed.ContainerID}}}
	driver.observe = func(context.Context, string, contracts.McpRuntimeSpec) (runtime.Observation, error) {
		return observed, failure
	}
	manager := observeTestManager(t, driver)
	if err := manager.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"identical", "replica order", "repeated failure"} {
		t.Run(scenario, func(t *testing.T) {
			if scenario == "replica order" {
				observed.Pods = []contracts.DeploymentPod{pods[1], pods[0]}
			}
			if scenario == "repeated failure" {
				failure = errors.New("API unavailable")
				if err := manager.Reconcile(t.Context()); !errors.Is(err, failure) {
					t.Fatal(err)
				}
			}
			if _, err := manager.mutateDeployment(t.Context(), "weather", func(d *contracts.Deployment) (*contracts.Deployment, error) {
				d.UpdatedAt = "2020-01-01T00:00:00Z"
				return d, nil
			}); err != nil {
				t.Fatal(err)
			}
			before := deploymentRecord(t, manager)
			revision := manager.WatchRepository("repo", nil)
			if err := manager.Reconcile(t.Context()); err != nil && !errors.Is(err, failure) {
				t.Fatal(err)
			}
			if after := deploymentRecord(t, manager); !reflect.DeepEqual(before, after) {
				t.Fatalf("unchanged observation rewrote deployment: before=%+v after=%+v", before, after)
			}
			if next := manager.WatchRepository("repo", nil); next.Value != revision.Value {
				t.Fatal("unchanged observation notified clients")
			}
		})
	}
	failure = nil
	observed.Status = runtime.StatusUnhealthy
	previous := manager.WatchRepository("repo", nil)
	if err := manager.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if current := deploymentRecord(t, manager); current.State != contracts.DeploymentUnhealthy || current.UpdatedAt == "2020-01-01T00:00:00Z" {
		t.Fatalf("real change was discarded: %+v", current)
	}
	if manager.WatchRepository("repo", nil).Value == previous.Value {
		t.Fatal("real change did not notify")
	}
}
