package adminapi

import (
	"net/http"
	"strconv"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/jsonvalue"
	"github.com/mcp-platform/manager/internal/toolpublication"
)

// --- Tool publications ----------------------------------------------------

// apiPublicationBody is the raw create/update body. Every member is a pointer so
// an absent `enabled` stays distinguishable from an explicit `false`, which the
// TypeScript resolves as `input.enabled ?? true` on create and
// `input.enabled ?? current.enabled` on update.
type apiPublicationBody struct {
	ID          *string                                  `json:"id"`
	DisplayName *string                                  `json:"displayName"`
	Description *string                                  `json:"description"`
	Enabled     *bool                                    `json:"enabled"`
	Draft       *[]contracts.ToolPublicationDraftBinding `json:"draft"`
}

// apiPublicationInput is a validated publication request.
type apiPublicationInput struct {
	// Input is the store-level input with Enabled already resolved.
	Input toolpublication.Input
	// EnabledSet reports whether the body carried an explicit `enabled`.
	EnabledSet bool
	// EnabledValue is the explicit value when EnabledSet is true.
	EnabledValue bool
}

// apiParsePublicationInput validates a request body the way
// `publicationInput()` does: the object must carry a string displayName, an
// optional string description, an optional boolean enabled and an optional
// draft array. `requireID` additionally requires a string id (create).
func apiParsePublicationInput(value any, requireID bool) (apiPublicationInput, bool) {
	var body apiPublicationBody
	if err := jsonvalue.Decode(value, &body); err != nil {
		return apiPublicationInput{}, false
	}
	if requireID && body.ID == nil {
		return apiPublicationInput{}, false
	}
	if body.DisplayName == nil {
		return apiPublicationInput{}, false
	}
	parsed := apiPublicationInput{Input: toolpublication.Input{DisplayName: *body.DisplayName}}
	if body.ID != nil {
		parsed.Input.ID = *body.ID
	}
	if body.Description != nil {
		parsed.Input.Description = *body.Description
	}
	if body.Enabled != nil {
		parsed.EnabledSet = true
		parsed.EnabledValue = *body.Enabled
		parsed.Input.Enabled = *body.Enabled
	}
	if body.Draft != nil {
		parsed.Input.Draft = *body.Draft
	}
	return parsed, true
}

// apiToolPublications answers GET and POST /api/tool-publications.
func (api *API) apiToolPublications(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	publications := api.plane.Publications()
	if publications == nil {
		apiError(w, http.StatusServiceUnavailable, "Tool publications are not configured")
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodGet {
		apiWriteJSON(w, http.StatusOK, publications.List())
		return
	}
	body, ok := api.apiReadBodyOrFail(w, r)
	if !ok {
		return
	}
	parsed, valid := apiParsePublicationInput(body, true)
	if !valid {
		apiError(w, http.StatusBadRequest, "Invalid tool publication")
		return
	}
	// The TypeScript defaults an omitted `enabled` to true on create.
	if !parsed.EnabledSet {
		parsed.Input.Enabled = true
	}
	publication, err := publications.Create(ctx, parsed.Input)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{
		Action: "tool-publication.create", ServerID: publication.ID, Target: publication.DisplayName,
	})
	apiWriteJSON(w, http.StatusCreated, publication)
}

// apiToolPublication answers GET, PUT and DELETE /api/tool-publications/:id.
func (api *API) apiToolPublication(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet, http.MethodPut, http.MethodDelete) {
		return // wrong method: the 405 and its Allow header are written
	}
	publications := api.plane.Publications()
	if publications == nil {
		apiError(w, http.StatusServiceUnavailable, "Tool publications are not configured")
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	current := publications.Get(id)
	if current == nil {
		apiError(w, http.StatusNotFound, "Unknown tool publication")
		return
	}
	switch r.Method {
	case http.MethodGet:
		apiWriteJSON(w, http.StatusOK, current)

	case http.MethodDelete:
		if err := publications.Delete(ctx, id); err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := api.apiPublish(ctx); err != nil {
			apiWriteJSON(w, http.StatusServiceUnavailable, map[string]any{
				"deleted": true,
				"error":   "发布集记录已删除，但 Gateway 同步失败：" + err.Error() + "。请检查当前入口状态。",
			})
			return
		}
		api.apiAuditWrite(ctx, r, apiAuditEntry{
			Action: "tool-publication.delete", ServerID: id, Target: current.DisplayName,
		})
		apiWriteJSON(w, http.StatusOK, map[string]any{"ok": true})

	default:
		body, ok := api.apiReadBodyOrFail(w, r)
		if !ok {
			return
		}
		parsed, valid := apiParsePublicationInput(body, false)
		if !valid {
			apiError(w, http.StatusBadRequest, "Invalid tool publication")
			return
		}
		// The TypeScript keeps the stored value when `enabled` is omitted.
		if !parsed.EnabledSet {
			parsed.Input.Enabled = current.Enabled
		}
		updated, err := publications.Update(ctx, id, parsed.Input)
		if err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		// An activation state change must reach the Gateway, so the route
		// snapshot is republished only when the effective flag moved.
		if updated.Enabled != current.Enabled && updated.ActiveRevision != nil {
			if err := api.apiPublish(ctx); err != nil {
				apiWriteJSON(w, http.StatusServiceUnavailable, map[string]any{
					"saved": true,
					"id":    updated.ID,
					"error": "发布集已保存，但 Gateway 同步失败：" + err.Error() + "。请重试保存。",
				})
				return
			}
		}
		apiWriteJSON(w, http.StatusOK, updated)
	}
}

// apiToolPublicationValidate answers POST /api/tool-publications/:id/validate.
func (api *API) apiToolPublicationValidate(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	publications := api.plane.Publications()
	if publications == nil {
		apiError(w, http.StatusServiceUnavailable, "Tool publications are not configured")
		return
	}
	id := r.PathValue("id")
	publication := publications.Get(id)
	if publication == nil {
		apiError(w, http.StatusNotFound, "Unknown tool publication")
		return
	}
	tools, err := toolpublication.ResolveBindings(*publication, api.plane.PublicationSource)
	if err != nil {
		apiWriteJSON(w, http.StatusConflict, map[string]any{"valid": false, "error": err.Error()})
		return
	}
	apiWriteJSON(w, http.StatusOK, map[string]any{"valid": true, "tools": tools})
}

// apiToolPublicationPublish answers POST /api/tool-publications/:id/publish.
func (api *API) apiToolPublicationPublish(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	publications := api.plane.Publications()
	if publications == nil {
		apiError(w, http.StatusServiceUnavailable, "Tool publications are not configured")
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	publication := publications.Get(id)
	if publication == nil {
		apiError(w, http.StatusNotFound, "Unknown tool publication")
		return
	}
	lookup := api.plane.PublicationSource
	if grant := managementGrant(r); grant != nil {
		var err error
		lookup, err = api.authorizeManagementPublication(ctx, grant, *publication)
		if err != nil {
			apiError(w, http.StatusForbidden, err.Error())
			return
		}
	}
	tools, err := toolpublication.ResolveBindings(*publication, lookup)
	if err != nil {
		apiWriteJSON(w, http.StatusConflict, map[string]any{"valid": false, "error": err.Error()})
		return
	}
	activated, err := publications.Activate(ctx, *publication, tools)
	if err != nil {
		apiWriteJSON(w, http.StatusConflict, map[string]any{"valid": false, "error": err.Error()})
		return
	}
	if err := api.apiPublish(ctx); err != nil {
		revision := 0
		if activated.ActiveRevision != nil {
			revision = activated.ActiveRevision.Revision
		}
		apiWriteJSON(w, http.StatusServiceUnavailable, map[string]any{
			"valid": true, "persistedRevision": revision,
			"error": "发布集修订版 " + strconv.Itoa(revision) + " 已保存，但 Gateway 同步失败：" + err.Error() + "。请重试发布。",
		})
		return
	}
	target := ""
	if activated.ActiveRevision != nil {
		target = "revision:" + strconv.FormatInt(int64(activated.ActiveRevision.Revision), 10)
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "tool-publication.publish", ServerID: id, Target: target})
	apiWriteJSON(w, http.StatusOK, activated)
}
