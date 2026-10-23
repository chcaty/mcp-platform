package control

import (
	"net/http"
	"strconv"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/platform"
	"github.com/mcp-platform/manager/internal/playground"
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
	if err := platform.DecodeInto(value, &body); err != nil {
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
func (api *ControlAPI) apiToolPublications(w http.ResponseWriter, r *http.Request) {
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
func (api *ControlAPI) apiToolPublication(w http.ResponseWriter, r *http.Request) {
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
func (api *ControlAPI) apiToolPublicationValidate(w http.ResponseWriter, r *http.Request) {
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
	tools, err := toolpublication.ResolveBindings(*publication, api.plane.publicationSource)
	if err != nil {
		apiWriteJSON(w, http.StatusConflict, map[string]any{"valid": false, "error": err.Error()})
		return
	}
	apiWriteJSON(w, http.StatusOK, map[string]any{"valid": true, "tools": tools})
}

// apiToolPublicationPublish answers POST /api/tool-publications/:id/publish.
func (api *ControlAPI) apiToolPublicationPublish(w http.ResponseWriter, r *http.Request) {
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
	tools, err := toolpublication.ResolveBindings(*publication, api.plane.publicationSource)
	if err != nil {
		apiWriteJSON(w, http.StatusConflict, map[string]any{"valid": false, "error": err.Error()})
		return
	}
	activated, err := publications.Activate(ctx, id, tools)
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

// --- Playground -----------------------------------------------------------

// apiPlaygroundToolCall answers POST /api/playground/:server/tools/:tool/call.
func (api *ControlAPI) apiPlaygroundToolCall(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	registry := api.plane.Registry()
	if registry == nil {
		api.apiSubsystemUnavailable(w, "Gateway registry")
		return
	}
	ctx := r.Context()
	serverID := r.PathValue("server")
	toolName := r.PathValue("tool")
	if _, ok := registry.Get(serverID); !ok {
		apiError(w, http.StatusNotFound, "Unknown MCP server")
		return
	}
	body, ok := api.apiReadBodyOrFail(w, r)
	if !ok {
		return
	}
	object := apiObjectBody(body)
	arguments := map[string]any{}
	var meta map[string]any
	if object != nil {
		if provided, isObject := object["arguments"].(map[string]any); isObject {
			arguments = provided
		}
		if provided, isObject := object["_meta"].(map[string]any); isObject {
			meta = provided
		}
	}
	result, err := playground.New(registry).CallTool(ctx, playground.Request{
		ServerID:      serverID,
		ToolName:      toolName,
		Arguments:     arguments,
		Meta:          meta,
		SimulatedUser: apiSimulatedUserCredential(r),
		RequestID:     apiRequestID(r),
	})
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	apiWriteJSON(w, http.StatusOK, result)
}

// apiPlaygroundResourceRead answers POST /api/playground/:server/resources/read.
func (api *ControlAPI) apiPlaygroundResourceRead(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	registry := api.plane.Registry()
	if registry == nil {
		api.apiSubsystemUnavailable(w, "Gateway registry")
		return
	}
	ctx := r.Context()
	serverID := r.PathValue("server")
	entry, ok := registry.Get(serverID)
	if !ok || entry.Status != ServerConnected {
		apiError(w, http.StatusNotFound, "MCP server is not connected")
		return
	}
	body, ok := api.apiReadBodyOrFail(w, r)
	if !ok {
		return
	}
	object := apiObjectBody(body)
	uri, _ := apiStringField(object, "uri")
	if uri == "" {
		apiError(w, http.StatusBadRequest, "uri is required")
		return
	}
	var meta map[string]any
	if object != nil {
		if provided, isObject := object["_meta"].(map[string]any); isObject {
			meta = provided
		}
	}
	result, err := playground.New(registry).ReadResource(ctx, playground.Request{
		ServerID:      serverID,
		URI:           uri,
		Meta:          meta,
		SimulatedUser: apiSimulatedUserCredential(r),
		RequestID:     apiRequestID(r),
	})
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	apiWriteJSON(w, http.StatusOK, result)
}

// apiPlaygroundPromptGet answers
// POST /api/playground/:server/prompts/:prompt/get.
func (api *ControlAPI) apiPlaygroundPromptGet(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	registry := api.plane.Registry()
	if registry == nil {
		api.apiSubsystemUnavailable(w, "Gateway registry")
		return
	}
	ctx := r.Context()
	serverID := r.PathValue("server")
	promptName := r.PathValue("prompt")
	entry, ok := registry.Get(serverID)
	if !ok || entry.Status != ServerConnected {
		apiError(w, http.StatusNotFound, "MCP server is not connected")
		return
	}
	body, ok := api.apiReadBodyOrFail(w, r)
	if !ok {
		return
	}
	object := apiObjectBody(body)
	arguments := map[string]any{}
	if object != nil {
		if provided, isObject := object["arguments"].(map[string]any); isObject {
			arguments = provided
		}
	}
	result, err := playground.New(registry).GetPrompt(ctx, playground.Request{
		ServerID:        serverID,
		PromptName:      promptName,
		PromptArguments: arguments,
		SimulatedUser:   apiSimulatedUserCredential(r),
		RequestID:       apiRequestID(r),
	})
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	apiWriteJSON(w, http.StatusOK, result)
}
