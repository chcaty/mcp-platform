package node

import (
	"reflect"
	"testing"

	"github.com/mcp-platform/contracts"
)

// TestReplicaRoutingRisk pins which configurations are reported: only a server
// that publishes more than one replica while task ownership is not shared.
func TestReplicaRoutingRisk(t *testing.T) {
	t.Parallel()
	servers := map[string]contracts.RouteServerEntry{
		"multi":   {Pods: []contracts.RoutePodEntry{{PodID: "a"}, {PodID: "b"}}},
		"single":  {Pods: []contracts.RoutePodEntry{{PodID: "a"}}},
		"no-pods": {URL: "http://service-only"},
	}

	// A shared store makes a poll routable from any replica, so nothing is at risk.
	if got := replicaRoutingRisk(servers, true); got != nil {
		t.Fatalf("replicaRoutingRisk(shared) = %v, want nil", got)
	}

	got := replicaRoutingRisk(servers, false)
	if !reflect.DeepEqual(got, []string{"multi"}) {
		t.Fatalf("replicaRoutingRisk(unshared) = %v, want [multi]", got)
	}
}

// TestReplicaRoutingRiskReportsOncePerSet pins the "warn once" behaviour: the
// snapshot is re-applied on every Manager publish, so an unchanged offending set
// must not warn again, while a *changed* set must.
func TestReplicaRoutingRiskReportsOncePerSet(t *testing.T) {
	t.Parallel()
	// A bare Node is enough: the method reads only the store and the memo field.
	n := &Node{}
	one := map[string]contracts.RouteServerEntry{
		"multi": {Pods: []contracts.RoutePodEntry{{PodID: "a"}, {PodID: "b"}}},
	}

	if got := n.replicaRoutingRiskToReport(one); !reflect.DeepEqual(got, []string{"multi"}) {
		t.Fatalf("first report = %v, want [multi]", got)
	}
	if got := n.replicaRoutingRiskToReport(one); got != nil {
		t.Fatalf("repeat report = %v, want nil (unchanged set must not warn twice)", got)
	}

	// The offending set changed, so it is worth saying again.
	two := map[string]contracts.RouteServerEntry{
		"multi": {Pods: []contracts.RoutePodEntry{{PodID: "a"}, {PodID: "b"}}},
		"other": {Pods: []contracts.RoutePodEntry{{PodID: "c"}, {PodID: "d"}}},
	}
	if got := n.replicaRoutingRiskToReport(two); !reflect.DeepEqual(got, []string{"multi", "other"}) {
		t.Fatalf("changed-set report = %v, want [multi other]", got)
	}

	// Recovery clears the memo, so a later regression is reported again.
	if got := n.replicaRoutingRiskToReport(map[string]contracts.RouteServerEntry{}); got != nil {
		t.Fatalf("healthy report = %v, want nil", got)
	}
	if got := n.replicaRoutingRiskToReport(one); !reflect.DeepEqual(got, []string{"multi"}) {
		t.Fatalf("report after recovery = %v, want [multi]", got)
	}
}
