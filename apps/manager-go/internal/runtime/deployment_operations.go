package runtime

import (
	"context"
	"fmt"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/platform"
)

// Deploy deploys an MCP from a synced repository at the given image tag,
// replacing any existing deployment of the same id and remembering the
// previous image.
//
// Mirroring the TypeScript implementation, a runtime failure does not surface
// as an error: the deployment record is persisted with state "error" and its
// message, and that record is returned. Only catalog/validation failures and
// persistence failures are reported as errors.
func (m *DeploymentManager) Deploy(ctx context.Context, options DeployOptions) (*contracts.Deployment, error) {
	key := options.DeployID
	if key == "" {
		key = options.McpID
	}
	var deployment *contracts.Deployment
	err := m.runExclusive(key, func() error {
		var innerErr error
		deployment, innerErr = m.deploy(ctx, options)
		return innerErr
	})
	return deployment, err
}

func (m *DeploymentManager) deploy(ctx context.Context, options DeployOptions) (*contracts.Deployment, error) {
	if err := database.EnsureLoaded(ctx, m.store); err != nil {
		return nil, err
	}
	entry := options.Manifest
	if entry == nil {
		// Direct deployments use the current repository. A build pipeline supplies
		// its scanned manifest so a branch move cannot change the runtime spec
		// after the image was built.
		if err := m.catalog.Sync(ctx, []string{options.RepoID}); err != nil {
			return nil, err
		}
		view, err := m.catalog.Get(ctx, options.RepoID)
		if err != nil {
			return nil, err
		}
		if view != nil && view.Checkout != nil && view.Checkout.Error != "" {
			return nil, fmt.Errorf("repository %q sync failed: %s", options.RepoID, view.Checkout.Error)
		}
		entry, err = m.catalog.FindMcp(ctx, options.RepoID, options.McpID)
		if err != nil {
			return nil, err
		}
	}
	if entry == nil {
		return nil, fmt.Errorf("MCP \"%s\" was not found in repository \"%s\"", options.McpID, options.RepoID)
	}
	if options.Manifest != nil && (entry.RepoID != options.RepoID || entry.ID != options.McpID || entry.Commit == "") {
		return nil, fmt.Errorf("deployment manifest does not match %s/%s or has no commit", options.RepoID, options.McpID)
	}
	if options.Digest != "" && !validManifestDigest(options.Digest) {
		return nil, fmt.Errorf("deployment image digest is invalid")
	}
	if options.DeployID != "" && !deploymentIDPattern.MatchString(options.DeployID) {
		return nil, fmt.Errorf("Invalid deployment id \"%s\"", options.DeployID)
	}
	id := options.DeployID
	if id == "" {
		id = options.McpID
	}
	// A multi-endpoint MCP registers one gateway server per endpoint whose id is
	// fixed by the manifest, so a custom instance id cannot be honored (two
	// parallel instances would collide on the same endpoint server ids).
	if len(entry.Endpoints) > 0 && options.DeployID != "" && options.DeployID != options.McpID {
		return nil, fmt.Errorf("MCP \"%s\" declares multiple endpoints; a custom deployment id is not supported", options.McpID)
	}
	var endpoints []contracts.McpEndpoint
	if len(entry.Endpoints) > 0 {
		endpoints = cloneDeploymentEndpoints(entry.Endpoints)
	}
	image := entry.ImageRepository + ":" + options.Tag
	runtimeSpec := applyDeploymentRuntimeOverrides(entry.Runtime, options.Resources, options.EnvOverrides, options.VolumeSizes)
	now := deploymentTimestamp()
	namespace := ""
	if m.driver.Kind() == "kubernetes" {
		namespace = m.driverNamespace
	}

	if _, err := m.mutateDeployment(ctx, id, func(previous *contracts.Deployment) (*contracts.Deployment, error) {
		deployment := contracts.Deployment{
			ID:             id,
			RepoID:         options.RepoID,
			McpID:          options.McpID,
			Image:          image,
			Digest:         options.Digest,
			ManifestCommit: entry.Commit,
			Driver:         m.driver.Kind(),
			Namespace:      namespace,
			State:          contracts.DeploymentStarting,
			Runtime:        &runtimeSpec,
			DeployedAt:     now,
			UpdatedAt:      now,
		}
		if previous != nil {
			deployment.DeployedAt = platform.FirstNonEmpty(previous.DeployedAt, now)
			// A custom instance ID can be reassigned by an administrator. Do not
			// expose or retain the other service's configuration or image history.
			if previous.RepoID == deployment.RepoID && previous.McpID == deployment.McpID {
				if options.Resume {
					deployment.ContainerID = previous.ContainerID
				}
				sanitized := sanitizeDeploymentRevision(*previous)
				previous = &sanitized
				deployment.PreviousRevision = rollbackRevisionFor(*previous)
				deployment.PreviousImage = previous.Image
				if deployment.PreviousRevision != nil {
					deployment.PreviousImage = deployment.PreviousRevision.Image
				}
			}
		}
		if len(options.EnvOverrides) > 0 {
			deployment.EnvOverrides = cloneDeploymentEnvOverrides(options.EnvOverrides)
		}
		if endpoints != nil {
			deployment.Endpoints = endpoints
		}
		return &deployment, nil
	}); err != nil {
		return nil, err
	}

	m.appendOperationLog(id, "[deploy] start "+image)
	return m.deployRecorded(ctx, id, image, runtimeSpec, options.EnvOverrides, options.Resume)
}

// deployRecorded runs the part of a deployment that does not depend on where the
// image and spec came from: resolve the runtime secrets, hand the spec to the
// driver, and persist either the healthy or the failed outcome.
//
// deploy() and deployImage() used to carry a byte-identical copy of this
// sequence, which is exactly how a change to the failure path (or to where the
// config revision is computed, or to the order of the two Mutates) lands in one
// and not the other.
func (m *DeploymentManager) deployRecorded(
	ctx context.Context,
	id, image string,
	runtimeSpec contracts.McpRuntimeSpec,
	envOverrides contracts.DeploymentEnvOverrides,
	resume bool,
) (*contracts.Deployment, error) {
	resolvedRuntime, err := resolveDeploymentRuntimeSecrets(runtimeSpec, envOverrides)
	if err != nil {
		return m.failDeployment(ctx, id, err)
	}
	recorded, err := m.getOrThrow(ctx, id)
	if err != nil {
		return nil, err
	}
	runtimeImage := imageWithDigest(image, recorded.Digest)
	result, deployErr := m.driver.Deploy(ctx, DeployInput{
		ID:                id,
		Image:             runtimeImage,
		Runtime:           resolvedRuntime,
		Network:           m.network,
		Namespace:         m.driverNamespace,
		OnLog:             func(line string) { m.appendOperationLog(id, line) },
		Resume:            resume,
		ResumeContainerID: recorded.ContainerID,
		ConfigRevision:    deploymentConfigRevisionHash(image, runtimeSpec),
	})
	if deployErr != nil {
		return m.failDeployment(ctx, id, deployErr)
	}
	if _, err := m.mutateDeployment(ctx, id, func(current *contracts.Deployment) (*contracts.Deployment, error) {
		if current == nil {
			return nil, nil
		}
		current.State = contracts.DeploymentHealthy
		if validManifestDigest(result.Digest) {
			current.Digest = result.Digest
		}
		current.InternalURL = result.InternalURL
		current.ContainerID = result.ContainerID
		current.UpdatedAt = deploymentTimestamp()
		current.Error = ""
		return current, nil
	}); err != nil {
		return nil, err
	}
	m.appendOperationLog(id, "[deploy] healthy at "+result.InternalURL)
	return m.getOrThrow(ctx, id)
}

// Rollback restores the previous image and unresolved runtime revision. It is a
// no-op (returning the current record) when there is nothing to roll back to.
func (m *DeploymentManager) Rollback(ctx context.Context, id string) (*contracts.Deployment, error) {
	var deployment *contracts.Deployment
	err := m.runExclusive(id, func() error {
		var innerErr error
		deployment, innerErr = m.rollback(ctx, id)
		return innerErr
	})
	return deployment, err
}

func (m *DeploymentManager) rollback(ctx context.Context, id string) (*contracts.Deployment, error) {
	deployment, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if deployment == nil {
		return nil, nil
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
func (m *DeploymentManager) Retry(ctx context.Context, id string) (*contracts.Deployment, error) {
	var deployment *contracts.Deployment
	err := m.runExclusive(id, func() error {
		var innerErr error
		deployment, innerErr = m.retry(ctx, id)
		return innerErr
	})
	return deployment, err
}

func (m *DeploymentManager) retry(ctx context.Context, id string) (*contracts.Deployment, error) {
	deployment, err := m.Get(ctx, id)
	if err != nil {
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
func (m *DeploymentManager) deployImage(
	ctx context.Context,
	id, image string,
	runtimeSpec *contracts.McpRuntimeSpec,
	previousImage string,
	resume bool,
	envOverrides contracts.DeploymentEnvOverrides,
	revision *contracts.DeploymentRevision,
) (*contracts.Deployment, error) {
	if err := database.EnsureLoaded(ctx, m.store); err != nil {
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
		deployment.DeployedAt = platform.FirstNonEmpty(previous.DeployedAt, now)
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

// failDeployment records a failed operation on the deployment and returns the
// persisted record with a nil error, mirroring the TS catch block. The error is
// only propagated when the record itself cannot be persisted.
func (m *DeploymentManager) failDeployment(ctx context.Context, id string, cause error) (*contracts.Deployment, error) {
	m.appendOperationLog(id, "[deploy] failed: "+cause.Error())
	if _, err := m.mutateDeployment(ctx, id, func(current *contracts.Deployment) (*contracts.Deployment, error) {
		if current == nil {
			return nil, nil
		}
		current.State = contracts.DeploymentError
		current.Error = cause.Error()
		current.UpdatedAt = deploymentTimestamp()
		return current, nil
	}); err != nil {
		return nil, err
	}
	return m.getOrThrow(ctx, id)
}
