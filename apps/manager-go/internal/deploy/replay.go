package deploy

import (
	"context"
	"fmt"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/configvalue"
	"github.com/mcp-platform/manager/internal/lifecycle"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

// Rollback restores the previous image and unresolved runtime revision. It is a
// no-op (returning the current record) when there is nothing to roll back to.
func (m *Manager) Rollback(ctx context.Context, id string) (*contracts.Deployment, error) {
	return m.RollbackForTarget(ctx, id, nil)
}

func (m *Manager) RollbackForTarget(ctx context.Context, id string, expected *lifecycle.DeploymentOwner) (*contracts.Deployment, error) {
	var deployment *contracts.Deployment
	err := m.runExclusive(ctx, id, func() error {
		var innerErr error
		deployment, innerErr = m.rollback(ctx, id, expected)
		return innerErr
	})
	return deployment, err
}

func (m *Manager) rollback(ctx context.Context, id string, expected *lifecycle.DeploymentOwner) (*contracts.Deployment, error) {
	deployment, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if deployment == nil {
		return nil, nil
	}
	var overrides contracts.DeploymentEnvOverrides
	if deployment.PreviousRevision != nil {
		overrides = deployment.PreviousRevision.EnvOverrides
	}
	if err := checkReplayTarget(expected, deployment, overrides); err != nil {
		return nil, err
	}
	if previous := deployment.PreviousRevision; previous != nil {
		// The API authorizes the current service. A reused custom deployment ID
		// must not turn rollback into permission to operate on a different MCP.
		if previous.RepoID != deployment.RepoID || previous.McpID != deployment.McpID {
			return nil, fmt.Errorf("deployment %s previous revision belongs to a different repository or MCP", id)
		}
		if previous.Runtime == nil {
			return nil, fmt.Errorf("deployment %s previous revision has no runtime spec", id)
		}
		return m.deployImage(ctx, id, previous.Image, previous.Runtime, deployment.Image, false, previous.EnvOverrides, previous)
	}
	if deployment.PreviousImage == "" {
		return deployment, nil
	}
	// Records from before revision persistence cannot reconstruct older runtime
	// configuration or a missing image digest. Preserve the legacy behavior,
	// and disclose the reduced guarantee in the operation log.
	m.appendOperationLog(id, "[deploy] legacy rollback: previous runtime revision and digest are unavailable; using current runtime configuration and the recorded image tag")
	return m.deployImage(ctx, id, deployment.PreviousImage, deployment.Runtime, deployment.PreviousImage, false, deployment.EnvOverrides, nil)
}

// Retry re-runs a failed deploy from where it stopped, using resume semantics
// so work the driver already did (image pull, a running container of the same
// image) is not repeated. It is safe to call on a healthy deployment.
func (m *Manager) Retry(ctx context.Context, id string) (*contracts.Deployment, error) {
	return m.RetryForTarget(ctx, id, nil)
}

func (m *Manager) RetryForTarget(ctx context.Context, id string, expected *lifecycle.DeploymentOwner) (*contracts.Deployment, error) {
	var deployment *contracts.Deployment
	err := m.runExclusive(ctx, id, func() error {
		var innerErr error
		deployment, innerErr = m.retry(ctx, id, expected)
		return innerErr
	})
	return deployment, err
}

func (m *Manager) retry(ctx context.Context, id string, expected *lifecycle.DeploymentOwner) (*contracts.Deployment, error) {
	deployment, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := checkReplayTarget(expected, deployment, nil); err != nil {
		return nil, err
	}
	if deployment == nil || deployment.Image == "" {
		return deployment, nil
	}
	previousImage := deployment.PreviousImage
	if previousImage == "" {
		previousImage = deployment.Image
	}
	return m.deployImage(ctx, id, deployment.Image, deployment.Runtime, previousImage, true, deployment.EnvOverrides, revisionFor(*deployment))
}

// deployImage redeploys a recorded image for an existing deployment, preserving
// the multi-endpoint shape and the repository/MCP provenance. It mirrors the
// TS private deployImage: a runtime failure is persisted on the record and
// returned without an error.
func (m *Manager) deployImage(
	ctx context.Context,
	id, image string,
	runtimeSpec *contracts.McpRuntimeSpec,
	previousImage string,
	resume bool,
	envOverrides contracts.DeploymentEnvOverrides,
	revision *contracts.DeploymentRevision,
) (*contracts.Deployment, error) {
	if err := statestore.EnsureLoaded(ctx, m.store); err != nil {
		return nil, err
	}
	previous, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	now := deploymentTimestamp()
	namespace := ""
	if m.driver.Kind() == "kubernetes" {
		namespace = m.driverNamespace
	}
	if namespace == "" && previous != nil {
		namespace = previous.Namespace
	}
	resolvedSpec := runtimeSpec
	if resolvedSpec == nil && previous != nil {
		resolvedSpec = previous.Runtime
	}
	if resolvedSpec == nil {
		return nil, fmt.Errorf("deployment %s has no runtime spec", id)
	}

	deployment := contracts.Deployment{
		ID:         id,
		Image:      image,
		Driver:     m.driver.Kind(),
		Namespace:  namespace,
		State:      contracts.DeploymentStarting,
		Runtime:    resolvedSpec,
		DeployedAt: now,
		UpdatedAt:  now,
	}
	if previous != nil {
		deployment.RepoID = previous.RepoID
		deployment.McpID = previous.McpID
		deployment.DeployedAt = configvalue.FirstNonEmpty(previous.DeployedAt, now)
		if resume {
			deployment.ContainerID = previous.ContainerID
		}
		if len(previous.Endpoints) > 0 {
			deployment.Endpoints = cloneDeploymentEndpoints(previous.Endpoints)
		}
	}
	if revision != nil {
		deployment.RepoID = revision.RepoID
		deployment.McpID = revision.McpID
		deployment.ReleaseID = revision.ReleaseID
		deployment.Digest = revision.Digest
		deployment.ManifestCommit = revision.ManifestCommit
		deployment.Endpoints = cloneDeploymentEndpoints(revision.Endpoints)
	}
	if previous != nil {
		if resume {
			deployment.PreviousRevision = previous.PreviousRevision
		} else {
			deployment.PreviousRevision = revisionFor(*previous)
		}
	}
	if deployment.McpID == "" {
		deployment.McpID = id
	}
	if len(envOverrides) > 0 {
		deployment.EnvOverrides = cloneDeploymentEnvOverrides(envOverrides)
	}
	deployment.PreviousImage = previousImage
	if previous != nil && previous.Image != "" && previous.Image != image {
		deployment.PreviousImage = previous.Image
	}

	if _, err := m.mutateDeployment(ctx, id, func(*contracts.Deployment) (*contracts.Deployment, error) {
		return &deployment, nil
	}); err != nil {
		return nil, err
	}

	m.appendOperationLog(id, "[deploy] start "+image)
	return m.deployRecorded(ctx, id, image, *resolvedSpec, deployment.EnvOverrides, resume)
}
