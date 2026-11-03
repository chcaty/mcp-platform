package gateway

import (
	"context"
	"fmt"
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
			if endpoint.server.ID == route.SourceServerID && endpoint.podID == route.PodID && route.AuditServerID == h.taskListScope(serverID) &&
				route.TargetID != "" && route.TargetID == tasktoken.TargetID(endpoint.server.Config.ToRouteServerEntry(), endpoint.podID, endpoint.server.Config.CapabilityRevision) {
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
	ownershipCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	for _, item := range result["tasks"].([]any) {
		task := contracts.ParseCreateTaskResultV1(map[string]any{"task": item})
		rewritten, err := h.ownedTaskListItem(ownershipCtx, endpoint, task, user)
		if err != nil {
			h.writeError(w, -32603, err.Error(), req.ID)
			return
		}
		if rewritten != nil {
			items = append(items, rewritten)
		}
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
		cursor, err := h.tasks.Tokens.Encode(tasktoken.Route{SourceServerID: nextEndpoint.server.ID, DownstreamTaskID: "list", AuthorizationID: nextEndpoint.server.ID, AuditServerID: h.taskListScope(serverID), PodID: nextEndpoint.podID, TargetID: tasktoken.TargetID(nextEndpoint.server.Config.ToRouteServerEntry(), nextEndpoint.podID, nextEndpoint.server.Config.CapabilityRevision), Generation: "v1", Kind: "list", Detail: next, ExpiresAt: &expires}, user)
		if err != nil {
			h.writeError(w, -32603, err.Error(), req.ID)
			return
		}
		result["nextCursor"] = cursor
	}
	h.writeResult(w, req.ID, result)
}

// A downstream Session is shared by platform identities. A list result cannot
// establish ownership: only a previously issued, unexpired task record can.
// Re-encode its token with the existing expiry instead of creating or renewing
// bookkeeping as issueTask does for a newly completed tools/call.
func (h *Handler) ownedTaskListItem(ctx context.Context, endpoint taskListEndpoint, task *contracts.CreateTaskResult, user *contracts.UserContext) (map[string]any, error) {
	if h.tasks.Store == nil {
		return nil, nil
	}
	key := h.taskRecordKey(&endpoint.server, task, endpoint.podID, user)
	record, err := h.tasks.Store.Get(ctx, key, endpoint.server.ID)
	if err != nil {
		return nil, fmt.Errorf("task ownership lookup: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if record == nil || record.OwnerHash != tasktoken.OwnerHash(user) || record.SourceServerID != endpoint.server.ID || record.PodID != endpoint.podID {
		return nil, nil
	}
	expires, err := time.Parse(time.RFC3339Nano, record.ExpiresAt)
	if err != nil || !expires.After(time.Now()) {
		return nil, nil
	}
	token, err := h.encodeTaskID(&endpoint.server, task, endpoint.podID, key, expires.UnixMilli(), user)
	if err != nil {
		return nil, err
	}
	return rewriteTaskID(task, token)["task"].(map[string]any), nil
}
