package control

import (
	"net/http"
	"strings"

	"github.com/mcp-platform/contracts"
	mcpmanifest "github.com/mcp-platform/manager/internal/manifest"
	"github.com/mcp-platform/manager/internal/runtime"
)

// --- Deployments ----------------------------------------------------------

// apiContainerLogView is the `{lines, missing}` container-log body.
type apiContainerLogView struct {
	Lines   []string `json:"lines"`
	Missing bool     `json:"missing"`
}

// apiDeployments answers GET and POST /api/deployments.
func (api *ControlAPI) apiDeployments(w http.ResponseWriter, r *http.Request) {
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
		query, err := parseHistoryQuery(r.URL.Query())
		if err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		if query.current {
			items, err := manager.CurrentForService(ctx, query.repoID, query.mcpID, func(id string) bool { return api.allowsMCP(r, id) })
			if err != nil {
				apiError(w, http.StatusInternalServerError, err.Error())
				return
			}
			apiWriteJSON(w, http.StatusOK, items)
			return
		}
		if query.paged {
			items, err := manager.ListPage(ctx, query.repoID, query.mcpID, query.limit, query.offset, func(mcpID string) bool { return api.allowsMCP(r, mcpID) })
			if err != nil {
				apiError(w, http.StatusInternalServerError, err.Error())
				return
			}
			apiWriteJSON(w, http.StatusOK, items)
			return
		}
		deployments, err := manager.List(ctx)
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		filtered := make([]contracts.Deployment, 0, len(deployments))
		for _, d := range deployments {
			if api.allowsMCP(r, d.McpID) {
				filtered = append(filtered, d)
			}
		}
		apiWriteJSON(w, http.StatusOK, filtered)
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
	if !repoOK || !mcpOK || !tagOK {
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
	envOverrides, envError := runtime.NormalizeEnvOverridesField(rawOverrides, !overridesPresent)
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
	previous, err := manager.Get(ctx, targetID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if previous != nil && !api.requireMCP(w, r, previous.McpID) {
		return
	}
	if !api.requireDeploymentSecretScope(w, r, repoID, mcpID, targetID, envOverrides) {
		return
	}
	deployment, err := manager.Deploy(ctx, runtime.DeployOptions{
		RepoID:       repoID,
		McpID:        mcpID,
		Tag:          tag,
		DeployID:     deployID,
		Resources:    resources,
		EnvOverrides: envOverrides,
		VolumeSizes:  volumeSizes,
	})
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	var failure error
	if deployment.State == contracts.DeploymentError && deployment.Error != "" {
		failure = apiErrorMessage(deployment.Error)
	}
	auditTarget := targetID + ":" + tag
	api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "deployment.deploy", ServerID: deployment.ID, Target: auditTarget, Failure: failure})
	if err := api.apiPublish(ctx); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	api.apiSyncDeploymentServers(ctx, deployment, deployment.State == contracts.DeploymentHealthy, previous)
	apiWriteJSON(w, http.StatusOK, deployment)
}

// apiDeployment answers GET and DELETE /api/deployments/:id.
func (api *ControlAPI) apiDeployment(w http.ResponseWriter, r *http.Request) {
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
	if r.Method == http.MethodGet {
		deployment, err := manager.Get(ctx, id)
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if deployment == nil {
			apiError(w, http.StatusNotFound, "Unknown deployment")
			return
		}
		if !api.requireMCP(w, r, deployment.McpID) {
			return
		}
		apiWriteJSON(w, http.StatusOK, deployment)
		return
	}

	existing, err := manager.Get(ctx, id)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing == nil {
		apiError(w, http.StatusNotFound, "Unknown deployment")
		return
	}
	if !api.requireMCP(w, r, existing.McpID) {
		return
	}
	// `?purgeStorage=true` also deletes the PVCs / named volumes behind the
	// instance. Opt-in, because it destroys data the stopped record is otherwise
	// kept for.
	removal := api.apiRemoveDeployment(ctx, id, false, apiQueryBool(r.URL.Query(), "purgeStorage", false))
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
	// inside apiRemoveDeployment; only the audit and the stopped record remain.
	api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "deployment.remove", ServerID: id, Failure: removal.Err})
	deployment, err := manager.Get(ctx, id)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	apiWriteJSON(w, http.StatusOK, deployment)
}

// apiDeploymentRollback answers POST /api/deployments/:id/rollback.
func (api *ControlAPI) apiDeploymentRollback(w http.ResponseWriter, r *http.Request) {
	api.apiDeploymentAction(w, r, "rollback")
}

// apiDeploymentRetry answers POST /api/deployments/:id/retry.
func (api *ControlAPI) apiDeploymentRetry(w http.ResponseWriter, r *http.Request) {
	api.apiDeploymentAction(w, r, "retry")
}

// apiDeploymentAction runs the shared rollback/retry flow: resolve the previous
// record, apply the action, audit it, republish and resynchronise the gateway
// registrations.
func (api *ControlAPI) apiDeploymentAction(w http.ResponseWriter, r *http.Request, action string) {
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
	previous, _ := manager.Get(ctx, id)
	if previous == nil {
		apiError(w, http.StatusNotFound, "Unknown deployment")
		return
	}
	if !api.requireMCP(w, r, previous.McpID) {
		return
	}
	var deployment *contracts.Deployment
	var err error
	if action == "rollback" {
		if previous.PreviousRevision != nil && !api.allowEnvSecrets(r, previous.PreviousRevision.EnvOverrides, previous.EnvOverrides) {
			apiError(w, http.StatusForbidden, secretScopeError)
			return
		}
		deployment, err = manager.Rollback(ctx, id)
	} else {
		deployment, err = manager.Retry(ctx, id)
	}
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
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
	api.apiSyncDeploymentServers(ctx, deployment, deployment.State == contracts.DeploymentHealthy, previous)
	apiWriteJSON(w, http.StatusOK, deployment)
}

// apiDeploymentLog answers GET /api/deployments/:id/log.
func (api *ControlAPI) apiDeploymentLog(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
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
	deployment, err := manager.Get(ctx, id)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if deployment == nil {
		apiError(w, http.StatusNotFound, "Unknown deployment")
		return
	}
	if !api.requireMCP(w, r, deployment.McpID) {
		return
	}
	values := r.URL.Query()
	lines := apiQueryLines(values, "lines", 200, 0)
	if cursor, present, err := parseLogCursor(values); present {
		if err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		page, err := manager.ReadLogCursor(ctx, id, lines, cursor)
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		apiWriteJSON(w, http.StatusOK, page)
		return
	}
	if offset, present := apiQueryOffset(values); present {
		slice, err := manager.ReadLogSlice(ctx, id, lines, offset)
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		apiWriteJSON(w, http.StatusOK, slice)
		return
	}
	tail, err := manager.ReadLog(ctx, id, lines)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if tail == nil {
		tail = []string{}
	}
	apiWriteJSON(w, http.StatusOK, apiLogView{Lines: tail})
}

// apiDeploymentContainerLog answers GET /api/deployments/:id/container-log.
func (api *ControlAPI) apiDeploymentContainerLog(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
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
	deployment, err := manager.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if deployment == nil {
		apiError(w, http.StatusNotFound, "Unknown deployment")
		return
	}
	if !api.requireMCP(w, r, deployment.McpID) {
		return
	}
	logs, err := manager.ReadContainerLogs(r.Context(), r.PathValue("id"),
		apiQueryLines(r.URL.Query(), "lines", 300, 0), r.URL.Query().Get("since"))
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	lines := logs.Lines
	if lines == nil {
		lines = []string{}
	}
	apiWriteJSON(w, http.StatusOK, apiContainerLogView{Lines: lines, Missing: logs.Missing})
}
