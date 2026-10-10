package control

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mcp-platform/contracts"
)

// apiSyncDeploymentServers registers (or drops) every gateway server a
// deployment resolves to, mirroring `syncDeploymentServers`:
//
//   - a deployment that is not healthy has every registration of its previous
//     record removed;
//   - a healthy deployment registers one server per endpoint, removes the
//     endpoints that disappeared from the manifest and sweeps the stale ones.
func (api *ControlAPI) apiSyncDeploymentServers(ctx context.Context, deployment *contracts.Deployment, present bool, previous *contracts.Deployment) {
	if api.plane == nil {
		return
	}
	registry := api.plane.Registry()
	if registry == nil {
		return
	}
	previousIDs := DeploymentServerIDs(previous)
	if !present || deployment == nil || deployment.State != contracts.DeploymentHealthy || deployment.InternalURL == "" {
		for _, id := range previousIDs {
			_ = registry.Remove(ctx, id)
		}
		return
	}
	configs := DeploymentServerConfigs(deployment)
	currentIDs := make(map[string]bool, len(configs))
	for _, item := range configs {
		currentIDs[item.ID] = true
	}
	for _, id := range previousIDs {
		if !currentIDs[id] {
			_ = registry.Remove(ctx, id)
		}
	}
	for _, item := range configs {
		_, _ = registry.Reload(ctx, item.ID, item.Config)
	}
	SweepDeploymentStaleEndpoints(ctx, registry, deployment, currentIDs)
}

// apiDeploymentRemoval is the outcome of tearing one server's deployment down.
type apiDeploymentRemoval struct {
	// Removed is false when no deployment record held the id.
	Removed bool
	// Purged reports whether the persisted record was forgotten.
	Purged bool
	// Deployment is the pre-removal record, for auditing.
	Deployment *contracts.Deployment
	// Err reports a failed instance teardown. The gateway registry and the
	// persisted configuration are already clean in that case, so the caller
	// reports the error instead of failing the whole removal. The deployment
	// record is clean too — unless the failure happened while purging storage,
	// where it is deliberately kept as `stopped` so the purge can be retried
	// (Purged is false then).
	Err error
}

// apiRemoveDeployment tears down the deployment behind a server id, mirroring
// `removeDeploymentFor`:
//
//   - `purge` false (DELETE /api/deployments/:id) stops the instance and keeps
//     the record as `stopped` history;
//   - `purge` true (DELETE /api/servers/:id) forgets the record and its
//     operation log, so the service catalog cannot keep projecting it.
//
// `purgeStorage` additionally deletes the instance's PVCs / named volumes. It is
// irreversible and therefore never implied by `purge`: the caller has to ask for
// it explicitly, with `?purgeStorage=true`. A storage purge that fails leaves the
// record as `stopped` rather than forgotten, so the request stays retryable and a
// restart cannot redeploy the instance; `Purged` reports that outcome.
//
// Every gateway registration the deployment backed — one id, or one per
// endpoint of a multi-endpoint MCP — is removed from the live registry and from
// the persisted configuration, so a removed service cannot reappear as an
// unreachable external entry.
func (api *ControlAPI) apiRemoveDeployment(ctx context.Context, id string, purge, purgeStorage bool) apiDeploymentRemoval {
	if api.plane == nil {
		return apiDeploymentRemoval{}
	}
	deployments := api.plane.Deployments()
	if deployments == nil {
		return apiDeploymentRemoval{}
	}
	existing, err := deployments.FindByServerID(ctx, id)
	if err != nil || existing == nil {
		return apiDeploymentRemoval{}
	}
	serverIDs := DeploymentServerIDs(existing)
	var deployment *contracts.Deployment
	var removeErr error
	if purge {
		deployment, removeErr = deployments.Forget(ctx, existing.ID, purgeStorage)
	} else {
		deployment, removeErr = deployments.Remove(ctx, existing.ID, purgeStorage)
	}
	if registry := api.plane.Registry(); registry != nil {
		for _, serverID := range serverIDs {
			_ = registry.Remove(ctx, serverID)
		}
	}
	if store := api.plane.Config(); store != nil {
		for _, serverID := range serverIDs {
			_ = store.DeleteServer(ctx, serverID)
		}
	}
	_ = api.apiPublish(ctx)
	if deployment == nil {
		deployment = existing
	}
	// Purged reports what happened to the record, not what was asked for: a
	// storage purge that failed deliberately keeps the record as `stopped` (see
	// runtime.DeploymentManager.Forget) so the retry can still resolve it, and the
	// response must not claim the history is gone while it is still there.
	purged := false
	if purge {
		if remaining, err := deployments.FindByServerID(ctx, existing.ID); err == nil && remaining == nil {
			purged = true
		}
	}
	return apiDeploymentRemoval{Removed: true, Purged: purged, Deployment: deployment, Err: removeErr}
}

// HandlePipelineSettled runs the terminal-phase work for one pipeline.
//
// It is the Go counterpart of the `plane.pipelines.onSettled` hook in
// the removed apps/manager/src/control/control-api.ts, in the same order:
//
//  1. publish the route snapshot, so the Gateway can address the new instance;
//  2. register (or drop) the gateway servers the deployment resolves to, so the
//     Console lists it;
//  3. record `pipeline.finish`, with the pipeline id as subject because no HTTP
//     request produced it.
//
// An error is returned so the pipeline manager can record it on the terminal
// pipeline: the build and deploy really did finish, but the projection the
// operator is waiting for did not.
func (api *ControlAPI) HandlePipelineSettled(ctx context.Context, pipeline contracts.Pipeline, deployment *contracts.Deployment) error {
	var failures []error
	if api.plane != nil {
		if err := api.plane.PublishRoutes(ctx); err != nil {
			failures = append(failures, fmt.Errorf("publish routes: %w", err))
		}
	}

	present := deployment != nil && deployment.State == contracts.DeploymentHealthy
	api.apiSyncDeploymentServers(ctx, deployment, present, nil)

	if api.plane != nil {
		if store := api.plane.apiAudit(); store != nil {
			target := pipeline.RepoID + "/" + pipeline.McpID
			if pipeline.Tag != "" {
				target += "@" + pipeline.Tag
			}
			event := &contracts.AuditEvent{
				Timestamp:      time.Now().UTC().Format(time.RFC3339),
				RequestID:      pipeline.ID,
				Subject:        "pipeline:" + pipeline.ID,
				Username:       "pipeline:" + pipeline.ID,
				Action:         "pipeline.finish",
				ServerID:       pipeline.McpID,
				Target:         target,
				Allowed:        pipeline.Phase == contracts.PipelineDone,
				Error:          pipeline.Error,
				Authentication: apiSystemAuthentication(),
			}
			if err := store.Write(ctx, event); err != nil {
				failures = append(failures, fmt.Errorf("audit pipeline.finish: %w", err))
			}
		}
	}
	return errors.Join(failures...)
}
