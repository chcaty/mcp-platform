package gateway

import (
	"maps"
	"net/http"
	"sort"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/authz"
	"github.com/mcp-platform/gateway/internal/mcpmeta"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/gateway/internal/tasktoken"
	"github.com/mcp-platform/mcptasks"
)

func (h *Handler) legacyTaskCapabilities(user *contracts.UserContext, serverID string) map[string]any {
	result := map[string]any{}
	for _, server := range h.visibleServers(user, serverID) {
		if server.Protocol == nil || server.Protocol.NegotiatedVersion != mcptasks.ProtocolVersionV1 {
			continue
		}
		caps, err := mcptasks.ReadServerTaskCapabilitiesV1(server.Protocol.Capabilities)
		if err != nil {
			continue
		}
		if mcptasks.HasTaskToolCallCapabilityV1(caps) {
			result["requests"] = map[string]any{"tools": map[string]any{"call": map[string]any{}}}
		}
		if mcptasks.HasTaskCancelCapabilityV1(caps) {
			result["cancel"] = map[string]any{}
		}
		if mcptasks.HasTaskListCapabilityV1(caps) {
			result["list"] = map[string]any{}
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

type taskListEndpoint struct {
	server registry.ServerSnapshot
	podID  string
}

func (h *Handler) taskListScope(serverID string) string {
	if h.publication != nil {
		return h.publicationGrant()
	}
	return "aggregate:" + serverID
}

func (h *Handler) taskListEndpoints(user *contracts.UserContext, serverID string) []taskListEndpoint {
	var endpoints []taskListEndpoint
	for _, server := range h.visibleServers(user, serverID) {
		if server.Protocol == nil || server.Protocol.NegotiatedVersion != mcptasks.ProtocolVersionV1 {
			continue
		}
		caps, err := mcptasks.ReadServerTaskCapabilitiesV1(server.Protocol.Capabilities)
		grantID := server.ID
		if h.publication != nil {
			grantID = h.publicationGrant()
		}
		if err != nil || !mcptasks.HasTaskListCapabilityV1(caps) || !authz.Allowed(h.grants(), user, grantID, "call") {
			continue
		}
		if len(server.Pods) == 0 {
			endpoints = append(endpoints, taskListEndpoint{server: server})
		}
		for _, pod := range server.Pods {
			if pod.Status.Alive() {
				endpoints = append(endpoints, taskListEndpoint{server: server, podID: pod.PodID})
			}
		}
	}
	sort.Slice(endpoints, func(i, j int) bool {
		if endpoints[i].server.ID == endpoints[j].server.ID {
			return endpoints[i].podID < endpoints[j].podID
		}
		return endpoints[i].server.ID < endpoints[j].server.ID
	})
	return endpoints
}

// Each page belongs to one downstream replica. Signed cursors carry its exact
// continuation and are checked against the caller's current authorized scope.
func (h *Handler) handleTasksListV1(w http.ResponseWriter, r *http.Request, req *jsonRPCRequest, user *contracts.UserContext, requestID, serverID string) {
	if !h.tasks.enabled() || r.Header.Get("Mcp-Protocol-Version") != mcptasks.ProtocolVersionV1 {
		h.writeError(w, -32601, "tasks/list requires Tasks V1", req.ID)
		return
	}
	params, _ := req.Params.(map[string]any)
	if params == nil {
		params = map[string]any{}
	}
	if err := mcptasks.ValidateTaskRequestV1(mcptasks.MethodListV1, params); err != nil {
		h.writeError(w, -32602, err.Error(), req.ID)
		return
	}
	endpoints := h.taskListEndpoints(user, serverID)
	index, downstreamCursor := 0, ""
	if cursor, ok := params["cursor"].(string); ok && cursor != "" {
		route, err := h.tasks.Tokens.Decode(cursor, user)
		if err != nil || route.Kind != "list" || route.Generation != "v1" {
			h.writeError(w, -32602, "Invalid Tasks list cursor", req.ID)
			return
		}
		index = -1
		for i, endpoint := range endpoints {
			if endpoint.server.ID == route.SourceServerID && endpoint.podID == route.PodID && route.AuditServerID == h.taskListScope(serverID) {
				index = i
				break
			}
		}
		if index < 0 {
			h.writeError(w, -32602, "Tasks list cursor is outside the current scope", req.ID)
			return
		}
		downstreamCursor = route.Detail
	}
	if len(endpoints) == 0 {
		h.writeResult(w, req.ID, map[string]any{"tasks": []any{}})
		return
	}
	endpoint := endpoints[index]
	forwarded := mcpmeta.DownstreamParams(params, user, requestID)
	delete(forwarded, "cursor")
	if downstreamCursor != "" {
		forwarded["cursor"] = downstreamCursor
	}
	value, err := h.registry.RawRequestWith(r.Context(), endpoint.server.ID, registry.RawRequestOptions{Method: mcptasks.MethodListV1, Params: forwarded, ID: req.ID, PodID: endpoint.podID})
	if err != nil {
		h.writeError(w, -32603, err.Error(), req.ID)
		return
	}
	if err := mcptasks.ValidateWire("v1", "ListTasksResultV1Schema", value); err != nil {
		h.writeError(w, -32603, "Invalid downstream Tasks list: "+err.Error(), req.ID)
		return
	}
	result := maps.Clone(value.(map[string]any))
	items := make([]any, 0)
	for _, item := range result["tasks"].([]any) {
		task := contracts.ParseCreateTaskResultV1(map[string]any{"task": item})
		rewritten, message := h.issueTask(&endpoint.server, task, endpoint.podID, true, user)
		if message != "" {
			h.writeError(w, -32603, message, req.ID)
			return
		}
		items = append(items, rewritten["task"])
	}
	result["tasks"] = items
	next, _ := result["nextCursor"].(string)
	delete(result, "nextCursor")
	if next == "" {
		index++
	}
	if index < len(endpoints) {
		nextEndpoint := endpoints[index]
		expires := time.Now().Add(h.tasks.ttl()).UnixMilli()
		cursor, err := h.tasks.Tokens.Encode(tasktoken.Route{SourceServerID: nextEndpoint.server.ID, DownstreamTaskID: "list", AuthorizationID: nextEndpoint.server.ID, AuditServerID: h.taskListScope(serverID), PodID: nextEndpoint.podID, Generation: "v1", Kind: "list", Detail: next, ExpiresAt: &expires}, user)
		if err != nil {
			h.writeError(w, -32603, err.Error(), req.ID)
			return
		}
		result["nextCursor"] = cursor
	}
	h.writeResult(w, req.ID, result)
}
