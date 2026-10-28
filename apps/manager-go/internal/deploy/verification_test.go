package deploy

import (
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/runtime"
)

func TestRecordVerificationOnlyForCurrentHealthyDeployment(t *testing.T) {
	manager := observeTestManager(t, &dmFakeDriver{deployResult: runtime.DeployResult{ContainerID: "container", InternalURL: "http://service/mcp"}})
	current := deploymentRecord(t, manager)
	verification := contracts.DeploymentVerification{Status: "passed", CheckedAt: "2026-10-23T00:00:00Z", Endpoints: []contracts.DeploymentVerificationEndpoint{{ServerID: current.ID, Status: "passed"}}}

	staleImage := *current
	staleImage.Image = "stale:image"
	if _, err := manager.RecordVerification(t.Context(), staleImage, verification); err != nil {
		t.Fatal(err)
	}
	if got := deploymentRecord(t, manager).Verification; got != nil {
		t.Fatalf("stale image verification was stored: %+v", got)
	}
	staleInstance := *current
	staleInstance.ContainerID = "previous-container"
	if _, err := manager.RecordVerification(t.Context(), staleInstance, verification); err != nil {
		t.Fatal(err)
	}
	if got := deploymentRecord(t, manager).Verification; got != nil {
		t.Fatalf("stale instance verification was stored: %+v", got)
	}
	if _, err := manager.RecordVerification(t.Context(), *current, verification); err != nil {
		t.Fatal(err)
	}
	if got := deploymentRecord(t, manager).Verification; got == nil || got.Status != "passed" || len(got.Endpoints) != 1 {
		t.Fatalf("current image verification was not stored: %+v", got)
	}
	if _, err := manager.Deploy(t.Context(), Request{RepoID: "repo", McpID: "weather", Tag: "v2"}); err != nil {
		t.Fatal(err)
	}
	if got := deploymentRecord(t, manager).Verification; got != nil {
		t.Fatalf("new deployment retained old verification: %+v", got)
	}
}
