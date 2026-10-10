package control

import (
	"net/http"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/platform"
)

// apiAccessGrants answers GET and PUT /api/access-grants.
func (api *ControlAPI) apiAccessGrants(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet, http.MethodPut) {
		return // wrong method: the 405 and its Allow header are written
	}
	ctx := r.Context()
	if r.Method == http.MethodGet {
		grants := api.apiPlatformConfig().AccessGrants
		if grants == nil {
			grants = []contracts.AccessGrant{}
		}
		apiWriteJSON(w, http.StatusOK, grants)
		return
	}
	store := api.plane.Config()
	if store == nil {
		api.apiSubsystemUnavailable(w, "Platform configuration")
		return
	}
	body, ok := api.apiReadBodyOrFail(w, r)
	if !ok {
		return
	}
	grants, valid := platform.ValidAccessGrants(body)
	if !valid {
		apiError(w, http.StatusBadRequest, "Invalid access grants")
		return
	}
	if err := store.SetAccessGrants(ctx, grants); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := api.apiPublish(ctx); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	apiWriteJSON(w, http.StatusOK, grants)
}

// apiAudit answers GET /api/audit.
func (api *ControlAPI) apiAudit(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
		return // wrong method: the 405 and its Allow header are written
	}
	store := api.plane.apiAudit()
	if store == nil {
		api.apiSubsystemUnavailable(w, "Audit store")
		return
	}
	events, err := store.Recent(r.Context(), apiQueryInt(r.URL.Query(), "limit", 100))
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	apiWriteJSON(w, http.StatusOK, events)
}
