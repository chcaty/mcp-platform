package adminapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/deploy"
	"github.com/mcp-platform/manager/internal/platform/envoverrides"
	mcpmanifest "github.com/mcp-platform/manager/internal/source/manifest"
)

// --- Deployments ----------------------------------------------------------

// apiDeployments answers GET and POST /api/deployments.
func (api *API) apiDeployments(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	if api.apiGate(w, capabilityDeployments) {
		return
	}
	manager := api.plane.Deployments()
	if manager == nil {
		api.apiSubsystemUnavailable(w, "Deployment manager")
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodGet {
		api.apiListDeployments(w, r, manager)
		return
	}
	body, ok := api.apiReadBodyOrFail(w, r)
	if !ok {
		return
	}
	object := apiObjectBody(body)
	repoID, repoOK := apiStringField(object, "repoId")
	mcpID, mcpOK := apiStringField(object, "mcpId")
	tag, tagOK := apiStringField(object, "tag")
	if _, exists := object["releaseId"]; exists {
		apiError(w, http.StatusBadRequest, "releaseId is no longer supported; use tag from a successful build")
		return
	}
	if !repoOK || !mcpOK || !tagOK || strings.TrimSpace(tag) == "" {
		apiError(w, http.StatusBadRequest, "repoId, mcpId and tag are required")
		return
	}
	if !api.requireMCP(w, r, mcpID) {
		return
	}
	resources, resourceError := apiNormalizeDockerResources(object["resources"])
	if resourceError != "" {
		apiError(w, http.StatusBadRequest, resourceError)
		return
	}
	rawOverrides, overridesPresent := object["envOverrides"]
	envOverrides, envError := envoverrides.NormalizeField(rawOverrides, !overridesPresent)
	if envError != "" {
		apiError(w, http.StatusBadRequest, envError)
		return
	}
	volumeSizes, volumeError := mcpmanifest.NormalizeVolumeSizes(object["volumeSizes"])
	if volumeError != "" {
		apiError(w, http.StatusBadRequest, volumeError)
		return
	}
	deployID := ""
	if value, isString := apiStringField(object, "id"); isString && strings.TrimSpace(value) != "" {
		deployID = strings.TrimSpace(value)
	}
	targetID := deployID
	if targetID == "" {
		targetID = mcpID
	}
	previous, ok := api.deploymentTarget(w, r, repoID, mcpID, targetID, envOverrides)
	if !ok {
		return
	}
	builds := api.plane.Builds()
	if builds == nil {
		api.apiSubsystemUnavailable(w, "Build manager")
		return
	}
	jobs, err := builds.List(ctx)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	artifact, err := deploymentBuildForTag(jobs, repoID, mcpID, tag)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	deployment, err := manager.Deploy(ctx, deploy.Request{
		RepoID:         repoID,
		McpID:          mcpID,
		Tag:            tag,
		Digest:         artifact.Digest,
		Manifest:       artifact.Manifest,
		DeployID:       deployID,
		ExpectedTarget: api.modelTarget(r, previous),
		Resources:      resources,
		EnvOverrides:   envOverrides,
		VolumeSizes:    volumeSizes,
	})
	if err != nil {
		deploymentError(w, err, http.StatusBadRequest)
		return
	}
	var failure error
	if deployment.State == contracts.DeploymentError && deployment.Error != "" {
		failure = apiErrorMessage(deployment.Error)
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "deployment.deploy", ServerID: deployment.ID, Target: targetID + ":" + tag, Failure: failure})
	if err := api.apiPublish(ctx); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	api.plane.SyncDeploymentServers(ctx, deployment, previous)
	apiWriteJSON(w, http.StatusOK, api.deploymentView(r, *deployment))
}

// apiDeployment answers GET and DELETE /api/deployments/:id.
func (api *API) apiDeployment(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet, http.MethodDelete) {
		return // wrong method: the 405 and its Allow header are written
	}
	if api.apiGate(w, capabilityDeployments) {
		return
	}
	manager := api.plane.Deployments()
	if manager == nil {
		api.apiSubsystemUnavailable(w, "Deployment manager")
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	existing, ok := api.authorizedDeployment(w, r, manager, id)
	if !ok {
		return
	}
	if r.Method == http.MethodGet {
		apiWriteJSON(w, http.StatusOK, api.deploymentView(r, *existing))
		return
	}
	// `?purgeStorage=true` also deletes the PVCs / named volumes behind the
	// instance. Opt-in, because it destroys data the stopped record is otherwise
	// kept for.
	removal := api.plane.RemoveManagedServer(ctx, id, false, apiQueryBool(r.URL.Query(), "purgeStorage", false))
	if removal.CleanupErr != nil {
		api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "deployment.remove", ServerID: id, Failure: removal.CleanupErr})
		apiError(w, http.StatusInternalServerError, removal.CleanupErr.Error())
		return
	}
	if !removal.Removed {
		apiError(w, http.StatusNotFound, "Unknown deployment")
		return
	}
	// The registry and config cleanup for every endpoint server id happens
	// inside RemoveManagedServer; only the audit and the stopped record remain.
	api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "deployment.remove", ServerID: id, Failure: removal.Err})
	deployment, err := manager.Get(ctx, id)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	apiWriteJSON(w, http.StatusOK, api.deploymentView(r, *deployment))
}

// apiDeploymentRollback answers POST /api/deployments/:id/rollback.
func (api *API) apiDeploymentRollback(w http.ResponseWriter, r *http.Request) {
	api.apiDeploymentAction(w, r, "rollback")
}

// apiDeploymentRetry answers POST /api/deployments/:id/retry.
func (api *API) apiDeploymentRetry(w http.ResponseWriter, r *http.Request) {
	api.apiDeploymentAction(w, r, "retry")
}

// apiDeploymentAction runs the shared rollback/retry flow: resolve the previous
// record, apply the action, audit it, republish and resynchronise the gateway
// registrations.
func (api *API) apiDeploymentAction(w http.ResponseWriter, r *http.Request, action string) {
	if !api.methods(w, r, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	if api.apiGate(w, capabilityDeployments) {
		return
	}
	manager := api.plane.Deployments()
	if manager == nil {
		api.apiSubsystemUnavailable(w, "Deployment manager")
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	previous, ok := api.authorizedDeployment(w, r, manager, id)
	if !ok {
		return
	}
	var deployment *contracts.Deployment
	var err error
	expected := api.modelTarget(r, previous)
	if action == "rollback" {
		deployment, err = manager.RollbackForTarget(ctx, id, expected)
	} else {
		deployment, err = manager.RetryForTarget(ctx, id, expected)
	}
	if err != nil {
		deploymentError(w, err, http.StatusInternalServerError)
		return
	}
	if deployment == nil {
		apiError(w, http.StatusNotFound, "Unknown deployment")
		return
	}
	var failure error
	if deployment.State == contracts.DeploymentError && deployment.Error != "" {
		failure = apiErrorMessage(deployment.Error)
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{
		Action: "deployment." + action, ServerID: id, Target: deployment.Image, Failure: failure,
	})
	if err := api.apiPublish(ctx); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	api.plane.SyncDeploymentServers(ctx, deployment, previous)
	apiWriteJSON(w, http.StatusOK, api.deploymentView(r, *deployment))
}

func deploymentError(w http.ResponseWriter, err error, status int) {
	switch {
	case errors.Is(err, deploy.ErrTargetChanged):
		status = http.StatusConflict
	case errors.Is(err, deploy.ErrSecretBinding):
		status = http.StatusForbidden
	}
	apiError(w, status, err.Error())
}
