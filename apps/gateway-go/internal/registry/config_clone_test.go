package registry

import (
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestReloadOwnsItsRouteConfiguration(t *testing.T) {
	r := New()
	t.Cleanup(r.CloseAll)
	target := 4.0
	config := RouteConfig{
		Headers:        map[string]string{"Authorization": "secret"},
		Pods:           []contracts.RoutePodEntry{{PodID: "pod", URL: "http://pod.invalid"}},
		Authentication: &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "first"},
		Autoscaling:    &contracts.AutoscalingInfo{TargetActiveTasksPerReplica: &target},
	}
	if err := r.Reload(t.Context(), "service", config); err != nil {
		t.Fatal(err)
	}
	config.Headers["Authorization"] = "changed"
	config.Pods[0].URL = "http://other.invalid"
	config.Authentication.SecretRef = "second"
	*config.Autoscaling.TargetActiveTasksPerReplica = 9
	snapshot := r.Get("service")
	if snapshot.Config.Headers["Authorization"] != "secret" ||
		snapshot.Config.Pods[0].URL != "http://pod.invalid" ||
		snapshot.Config.Authentication.SecretRef != "first" ||
		*snapshot.Autoscaling.TargetActiveTasksPerReplica != 4 {
		t.Fatalf("caller changed a published route: %+v", snapshot.Config)
	}
}
