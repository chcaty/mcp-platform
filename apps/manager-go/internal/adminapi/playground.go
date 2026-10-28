package adminapi

import (
	"net/http"

	"github.com/mcp-platform/manager/internal/mcp/playground"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
)

// --- Playground -----------------------------------------------------------

// apiPlaygroundToolCall answers POST /api/playground/:server/tools/:tool/call.
func (api *API) apiPlaygroundToolCall(w http.ResponseWriter, r *http.Request) {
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
func (api *API) apiPlaygroundResourceRead(w http.ResponseWriter, r *http.Request) {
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
	if !ok || entry.Status != mcpstate.ServerConnected {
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
func (api *API) apiPlaygroundPromptGet(w http.ResponseWriter, r *http.Request) {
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
	if !ok || entry.Status != mcpstate.ServerConnected {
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
