package control

import (
	"net/http"
	"regexp"

	"github.com/mcp-platform/contracts"
)

var apiFullCommitPattern = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)

// --- Builds ---------------------------------------------------------------

// apiLogView is the `{lines}` log body.
type apiLogView struct {
	Lines []string `json:"lines"`
}

// apiBuilds answers GET and POST /api/builds.
func (api *ControlAPI) apiBuilds(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	if api.apiGate(w, capabilityBuilds) {
		return
	}
	manager := api.plane.Builds()
	if manager == nil {
		api.apiSubsystemUnavailable(w, "Build manager")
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
			apiError(w, http.StatusBadRequest, "current lookup is only available for deployments")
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
		jobs, err := manager.List(ctx)
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		filtered := make([]contracts.BuildJob, 0, len(jobs))
		for _, job := range jobs {
			if api.allowsMCP(r, job.McpID) {
				filtered = append(filtered, job)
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
	if !repoOK || !mcpOK {
		apiError(w, http.StatusBadRequest, "repoId and mcpId are required")
		return
	}
	if !api.requireMCP(w, r, mcpID) {
		return
	}
	ref := ""
	if value, present := object["ref"]; present {
		var ok bool
		ref, ok = value.(string)
		if !ok || !apiFullCommitPattern.MatchString(ref) {
			apiError(w, http.StatusBadRequest, "ref must be a full Git commit hash")
			return
		}
	}
	preset, ok := apiPipIndexPreset(object)
	if !ok {
		apiError(w, http.StatusBadRequest, "pipIndexPreset must be a supported PyPI source")
		return
	}
	job, err := manager.TriggerWithPreset(ctx, repoID, mcpID, ref, preset)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "build.trigger", ServerID: repoID, Target: mcpID})
	apiWriteJSON(w, http.StatusOK, job)
}

// apiBuild answers GET /api/builds/:id.
func (api *ControlAPI) apiBuild(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
		return // wrong method: the 405 and its Allow header are written
	}
	if api.apiGate(w, capabilityBuilds) {
		return
	}
	manager := api.plane.Builds()
	if manager == nil {
		api.apiSubsystemUnavailable(w, "Build manager")
		return
	}
	job, err := manager.Job(r.Context(), r.PathValue("id"))
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if job == nil {
		apiError(w, http.StatusNotFound, "Unknown build job")
		return
	}
	if !api.requireMCP(w, r, job.McpID) {
		return
	}
	apiWriteJSON(w, http.StatusOK, job)
}

// apiBuildLog answers GET /api/builds/:id/log. An `offset` parameter selects a
// paged slice instead of the tail.
func (api *ControlAPI) apiBuildLog(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
		return // wrong method: the 405 and its Allow header are written
	}
	if api.apiGate(w, capabilityBuilds) {
		return
	}
	manager := api.plane.Builds()
	if manager == nil {
		api.apiSubsystemUnavailable(w, "Build manager")
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	job, err := manager.Job(ctx, id)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if job == nil {
		apiError(w, http.StatusNotFound, "Unknown build job")
		return
	}
	if !api.requireMCP(w, r, job.McpID) {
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
		slice, err := manager.ReadLogSlice(ctx, id, lines, "offset", offset)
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

// apiBuildRetry answers POST /api/builds/:id/retry.
func (api *ControlAPI) apiBuildRetry(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	if api.apiGate(w, capabilityBuilds) {
		return
	}
	manager := api.plane.Builds()
	if manager == nil {
		api.apiSubsystemUnavailable(w, "Build manager")
		return
	}
	ctx := r.Context()
	existing, err := manager.Job(ctx, r.PathValue("id"))
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing == nil {
		apiError(w, http.StatusNotFound, "Unknown or non-retryable build job")
		return
	}
	if !api.requireMCP(w, r, existing.McpID) {
		return
	}
	job, err := manager.Retry(ctx, r.PathValue("id"))
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if job == nil {
		apiError(w, http.StatusNotFound, "Unknown or non-retryable build job")
		return
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "build.retry", ServerID: job.RepoID, Target: job.McpID})
	apiWriteJSON(w, http.StatusOK, job)
}
