package control

import (
	"errors"
	"net/http"

	"github.com/mcp-platform/manager/internal/lifecycle"
)

func (api *ControlAPI) apiBuildCancel(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) || api.apiGate(w, capabilityBuilds) {
		return
	}
	manager := api.plane.Builds()
	if manager == nil {
		api.apiSubsystemUnavailable(w, "Build manager")
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	existing, err := manager.Job(ctx, id)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing == nil {
		apiError(w, http.StatusNotFound, "Unknown build job")
		return
	}
	if !api.requireMCP(w, r, existing.McpID) {
		return
	}
	job, err := manager.Cancel(ctx, id)
	if err != nil {
		apiCancelError(w, err)
		return
	}
	if job == nil {
		apiError(w, http.StatusNotFound, "Unknown build job")
		return
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "build.cancel", ServerID: job.RepoID, Target: job.McpID})
	apiWriteJSON(w, http.StatusOK, api.buildView(r, *job))
}

func (api *ControlAPI) apiPipelineCancel(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) || api.apiGate(w, capabilityPipelines) {
		return
	}
	manager := api.plane.Pipelines()
	if manager == nil {
		api.apiSubsystemUnavailable(w, "Pipeline manager")
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	existing, err := manager.Get(ctx, id)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing == nil {
		apiError(w, http.StatusNotFound, "Unknown pipeline")
		return
	}
	if !api.requireMCP(w, r, existing.McpID) {
		return
	}
	p, err := manager.Cancel(ctx, id)
	if err != nil {
		apiCancelError(w, err)
		return
	}
	if p == nil {
		apiError(w, http.StatusNotFound, "Unknown pipeline")
		return
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "pipeline.cancel", ServerID: p.McpID, Target: p.RepoID + "/" + p.McpID})
	apiWriteJSON(w, http.StatusOK, api.pipelineView(r, *p))
}

func apiCancelError(w http.ResponseWriter, err error) {
	if errors.Is(err, lifecycle.ErrNotCancelable) {
		apiError(w, http.StatusConflict, "Task has passed its cancellation boundary; refresh its state")
		return
	}
	apiError(w, http.StatusInternalServerError, err.Error())
}
