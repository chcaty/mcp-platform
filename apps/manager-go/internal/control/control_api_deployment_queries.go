package control

import (
	"net/http"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/runtime"
)

// apiContainerLogView is the `{lines, missing}` container-log body.
type apiContainerLogView struct {
	Lines   []string `json:"lines"`
	Missing bool     `json:"missing"`
}

// authorizedDeployment keeps missing records, storage failures, and MCP access
// checks consistent across details, logs, removal, rollback, and retry.
func (api *ControlAPI) authorizedDeployment(w http.ResponseWriter, r *http.Request, manager *runtime.DeploymentManager, id string) (*contracts.Deployment, bool) {
	deployment, err := manager.Get(r.Context(), id)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return nil, false
	}
	if deployment == nil {
		apiError(w, http.StatusNotFound, "Unknown deployment")
		return nil, false
	}
	if !api.requireMCP(w, r, deployment.McpID) {
		return nil, false
	}
	return deployment, true
}

func (api *ControlAPI) apiListDeployments(w http.ResponseWriter, r *http.Request, manager *runtime.DeploymentManager) {
	ctx := r.Context()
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
	if _, ok := api.authorizedDeployment(w, r, manager, id); !ok {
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
	if _, ok := api.authorizedDeployment(w, r, manager, r.PathValue("id")); !ok {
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
