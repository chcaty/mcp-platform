package tasktoken

import (
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestTargetIdentitySurvivesConnectionsButBindsRuntime(t *testing.T) {
	entry := contracts.RouteServerEntry{URL: "http://runtime/mcp", Transport: "http", Headers: map[string]string{"Authorization": "Bearer tenant-a"},
		Pods: []contracts.RoutePodEntry{{PodID: "pod-1", URL: "http://pod-1/mcp"}}}
	single := TargetID(entry, "", "generation-1")
	pinned := TargetID(entry, "pod-1", "generation-1")
	if single == "" || pinned == "" || single == pinned {
		t.Fatal("runtime targets were not independently identified")
	}
	if single != TargetID(entry, "", "generation-1") || pinned != TargetID(entry, "pod-1", "generation-2") {
		t.Fatal("reconnecting or rolling changes lost a stable target")
	}
	if single == TargetID(entry, "", "generation-2") {
		t.Fatal("single-address replacement kept its target identity")
	}
	entry.URL = "http://replacement/mcp"
	if single == TargetID(entry, "", "generation-1") || pinned != TargetID(entry, "pod-1", "generation-1") {
		t.Fatal("service address change rebound a pinned replica or retained old single-address target")
	}
	entry.Headers["Authorization"] = "Bearer tenant-b"
	if pinned == TargetID(entry, "pod-1", "generation-1") {
		t.Fatal("downstream credential change retained a task namespace")
	}
	if TargetID(entry, "missing-pod", "generation-1") != "" {
		t.Fatal("unknown pinned replica fell back to the service address")
	}
}
