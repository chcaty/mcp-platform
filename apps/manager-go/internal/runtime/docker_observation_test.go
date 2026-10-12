package runtime

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/mcp-platform/contracts"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	mobyclient "github.com/moby/moby/client"
)

func TestDockerObserveRestoresIdentityFromOneInspect(t *testing.T) {
	info := container.InspectResponse{ID: "0123456789abcdef", State: &container.State{Status: container.StateRunning, Running: true}, NetworkSettings: &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{"mcp": {IPAddress: netip.MustParseAddr("10.0.0.4")}}}}
	var failure error
	fake := &fakeDocker{containerInspect: func(context.Context, string, mobyclient.ContainerInspectOptions) (mobyclient.ContainerInspectResult, error) {
		return mobyclient.ContainerInspectResult{Container: info}, failure
	}}
	driver := &DockerDriver{client: fake}
	observed, err := driver.Observe(t.Context(), "weather", contracts.McpRuntimeSpec{Port: 8080, McpPath: "/custom"})
	if err != nil || observed.Status != StatusHealthy || observed.ContainerID != info.ID || observed.InternalURL != "http://10.0.0.4:8080/custom" || len(observed.Pods) != 1 || observed.Pods[0].PodID != "0123456789ab" {
		t.Fatalf("observation = %+v, %v", observed, err)
	}
	if len(fake.inspectedContainers) != 1 {
		t.Fatal("status/address/pods came from separate inspections")
	}
	failure = errors.New("engine unavailable")
	if _, err := driver.Observe(t.Context(), "weather", contracts.McpRuntimeSpec{Port: 8080}); !errors.Is(err, failure) {
		t.Fatalf("unknown = %v", err)
	}
	if status, err := driver.Status(t.Context(), "weather"); !errors.Is(err, failure) || status == StatusMissing {
		t.Fatalf("failed inspection classified missing: %s, %v", status, err)
	}
	failure = cerrdefs.ErrNotFound
	if observation, err := driver.Observe(t.Context(), "weather", contracts.McpRuntimeSpec{Port: 8080}); err != nil || observation.Status != StatusMissing {
		t.Fatalf("missing = %+v, %v", observation, err)
	}
}
