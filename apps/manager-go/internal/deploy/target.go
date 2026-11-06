package deploy

import (
	"errors"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/lifecycle"
	"github.com/mcp-platform/manager/internal/platform/envoverrides"
)

var (
	ErrTargetChanged = errors.New("deployment target ownership changed; check the instance and retry")
	ErrSecretBinding = errors.New("Administrator permission required to change platform secret bindings or their destination")
)

// checkTarget runs against the record under the deployment lock. A queued
// deploy may create a free target, replace its admitted owner, or resume its
// own rollout. Only bindings already approved for the requested source apply.
func checkTarget(expected *lifecycle.DeploymentOwner, current *contracts.Deployment, requested lifecycle.DeploymentOwner, next contracts.DeploymentEnvOverrides) error {
	if expected == nil {
		return nil
	}
	owner := lifecycle.OwnerOf(current)
	if current != nil && (owner.McpID == "" || (owner != *expected && owner != requested)) {
		return ErrTargetChanged
	}
	var approved contracts.DeploymentEnvOverrides
	if current != nil && owner == requested {
		approved = current.EnvOverrides
	}
	if !envoverrides.ReusesSecrets(next, approved) {
		return ErrSecretBinding
	}
	return nil
}

func checkReplayTarget(expected *lifecycle.DeploymentOwner, current *contracts.Deployment, next contracts.DeploymentEnvOverrides) error {
	if expected == nil {
		return nil
	}
	return checkTarget(expected, current, *expected, next)
}
