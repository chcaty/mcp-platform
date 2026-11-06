package deploy

import (
	"errors"
	"reflect"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/lifecycle"
)

// By the time a scoped operation obtains the lock, the instance can belong to
// someone else. Reproduce that ordering without relying on goroutine timing.
func TestScopedOperationsDoNotTouchReassignedInstance(t *testing.T) {
	expected := &lifecycle.DeploymentOwner{RepoID: "repo", McpID: "permitted"}
	for _, operation := range []string{"deploy", "retry", "rollback"} {
		t.Run(operation, func(t *testing.T) {
			driver := &dmFakeDriver{}
			m := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
			current, err := m.Deploy(t.Context(), Request{RepoID: "repo", McpID: "weather", Tag: "original"})
			if err != nil {
				t.Fatal(err)
			}
			before := len(driver.inputs())
			switch operation {
			case "deploy":
				manifest := &contracts.CatalogMcp{RepoID: "repo", ID: "permitted", Commit: "commit", ImageRepository: "registry.local/permitted"}
				_, err = m.Deploy(t.Context(), Request{RepoID: "repo", McpID: "permitted", DeployID: current.ID, Tag: "new", Manifest: manifest, ExpectedTarget: expected})
			case "retry":
				_, err = m.RetryForTarget(t.Context(), current.ID, expected)
			case "rollback":
				_, err = m.RollbackForTarget(t.Context(), current.ID, expected)
			}
			if !errors.Is(err, ErrTargetChanged) {
				t.Fatalf("reassigned target: %v", err)
			}
			after, err := m.Get(t.Context(), current.ID)
			if err != nil || !reflect.DeepEqual(current, after) || len(driver.inputs()) != before {
				t.Fatal("rejected operation changed the other MCP's instance")
			}
		})
	}
}

func TestScopedDeployCanResumeItsOwnTargetButCannotRestoreARevokedBinding(t *testing.T) {
	driver := &dmFakeDriver{}
	manager := newDMTestManager(t, dmSingleEndpointCatalog(), driver)
	request := Request{RepoID: "repo", McpID: "weather", Tag: "v1", ExpectedTarget: &lifecycle.DeploymentOwner{}}
	if _, err := manager.Deploy(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	request.Resume = true
	request.Tag = "v2"
	if _, err := manager.Deploy(t.Context(), request); err != nil {
		t.Fatalf("cannot replay on the admitted MCP: %v", err)
	}
	request.EnvOverrides = contracts.DeploymentEnvOverrides{"TOKEN": {Kind: "secret", SecretRef: "env:OLD_BINDING"}}
	previous, _ := manager.Get(t.Context(), "weather")
	calls := len(driver.inputs())
	if _, err := manager.Deploy(t.Context(), request); !errors.Is(err, ErrSecretBinding) {
		t.Fatalf("revoked binding: %v", err)
	}
	current, err := manager.Get(t.Context(), "weather")
	if err != nil || !reflect.DeepEqual(current, previous) || len(driver.inputs()) != calls {
		t.Fatal("rejected binding changed the current deployment")
	}
}
