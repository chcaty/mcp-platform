package runtime

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/mcp-platform/contracts"
)

// removeOptionsFor translates one teardown request into driver remove options.
//
// The volume names come from the record's runtime snapshot — what was actually
// deployed — rather than from the current mcp.yaml, which may have been edited
// since (and whose volume set is then a different one). The Kubernetes driver
// ignores them and deletes by instance label.
func removeOptionsFor(deployment contracts.Deployment, purgeStorage bool) RemoveOptions {
	options := RemoveOptions{PurgeStorage: purgeStorage}
	if deployment.Runtime != nil && deployment.Runtime.Docker != nil {
		options.Volumes = slices.Sorted(maps.Keys(deployment.Runtime.Docker.Volumes))
	}
	return options
}

// markStopped records that the runtime instance is gone while keeping the record
// as the index a later removal — and its storage purge — resolves through.
//
// The state is set to `stopped` on purpose: RestoreDesiredState redeploys every
// record that is not stopped, so a record kept for a pending storage purge must
// not look like desired state or the next Manager start would recreate the
// instance the operator just deleted.
func (m *DeploymentManager) markStopped(ctx context.Context, id string) error {
	_, err := m.store.Mutate(ctx, func(document *DeploymentsDocument) error {
		current, ok := document.Deployments[id]
		if !ok {
			return nil
		}
		current.State = contracts.DeploymentStopped
		current.InternalURL = ""
		current.ContainerID = ""
		current.UpdatedAt = deploymentTimestamp()
		document.Deployments[id] = current
		return nil
	})
	return err
}

// Remove stops and deletes the runtime instance but keeps the record as
// "stopped". A teardown failure is returned as an error while the state record
// is still cleared, so a broken runtime cannot leave an undeletable entry.
// purgeStorage additionally destroys the instance's persistent storage.
// Returns (nil, nil) when the deployment is unknown.
func (m *DeploymentManager) Remove(ctx context.Context, id string, purgeStorage bool) (*contracts.Deployment, error) {
	var deployment *contracts.Deployment
	err := m.runExclusive(id, func() error {
		var innerErr error
		deployment, innerErr = m.remove(ctx, id, purgeStorage)
		return innerErr
	})
	return deployment, err
}

func (m *DeploymentManager) remove(ctx context.Context, id string, purgeStorage bool) (*contracts.Deployment, error) {
	deployment, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if deployment == nil {
		return nil, nil
	}
	m.appendOperationLog(id, "[deploy] removing instance")
	var teardownErr error
	if err := m.driver.Remove(ctx, id, removeOptionsFor(*deployment, purgeStorage)); err != nil {
		teardownErr = err
		m.appendOperationLog(id, "[deploy] instance teardown failed: "+err.Error())
	}
	if err := m.markStopped(ctx, id); err != nil {
		return nil, err
	}
	if teardownErr != nil {
		m.appendOperationLog(id, "[deploy] removed (state kept as stopped; instance cleanup pending)")
	} else {
		m.appendOperationLog(id, "[deploy] removed (state kept as stopped)")
	}
	updated, err := m.getOrThrow(ctx, id)
	if err != nil {
		return nil, err
	}
	return updated, teardownErr
}

// Forget drops the persisted record entirely (after stopping the instance) and
// removes its operation log. A teardown failure is returned as an error; the
// record is dropped anyway — except when the failure happened while purging
// storage, where dropping the record would make the failure permanent and is
// therefore refused: the record survives as `stopped` (markStopped) so the
// retry can resolve it while a restart cannot redeploy it. purgeStorage
// additionally destroys the instance's persistent storage. Returns (nil, nil)
// when the deployment is unknown; otherwise the pre-deletion snapshot is
// returned.
func (m *DeploymentManager) Forget(ctx context.Context, id string, purgeStorage bool) (*contracts.Deployment, error) {
	var deployment *contracts.Deployment
	err := m.runExclusive(id, func() error {
		var innerErr error
		deployment, innerErr = m.forget(ctx, id, purgeStorage)
		return innerErr
	})
	return deployment, err
}

func (m *DeploymentManager) forget(ctx context.Context, id string, purgeStorage bool) (*contracts.Deployment, error) {
	deployment, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if deployment == nil {
		return nil, nil
	}
	var teardownErr error
	if err := m.driver.Remove(ctx, id, removeOptionsFor(*deployment, purgeStorage)); err != nil {
		teardownErr = err
	}
	// A failed storage purge must stay retryable. The record is the only index
	// into the instance's volumes (it is what the next DELETE resolves through
	// FindByServerID, and what names them in RemoveOptions), so dropping it here
	// would turn a transient Engine/API failure — a volume still in use, a
	// revoked RBAC verb — into permanent data loss: the next DELETE would be a
	// 404 no-op while the volumes are still there. Keep the record and its
	// operation log, record why, and report both to the caller. The teardown
	// itself is idempotent, so a retry only redoes the part that failed.
	//
	// The record is kept as `stopped`, not as it was: the instance is gone, and
	// RestoreDesiredState redeploys every record that is not stopped, so leaving
	// the state alone would resurrect the instance the operator just deleted at
	// the next start.
	if purgeStorage && teardownErr != nil {
		if err := m.markStopped(ctx, id); err != nil {
			return deployment, errors.Join(teardownErr, err)
		}
		m.appendOperationLog(id, "[deploy] purge failed, record kept as stopped for a retry: "+teardownErr.Error())
		return deployment, teardownErr
	}
	if _, err := m.store.Mutate(ctx, func(document *DeploymentsDocument) error {
		delete(document.Deployments, id)
		return nil
	}); err != nil {
		return nil, err
	}
	// The record is the only index into the operation log; keep neither. A
	// missing file (deployment that never logged) is not an error.
	_ = os.Remove(filepath.Join(m.logDirectory, id+".log"))
	return deployment, teardownErr
}
