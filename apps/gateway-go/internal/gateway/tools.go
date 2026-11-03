package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/admission"
	"github.com/mcp-platform/gateway/internal/mcpmeta"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/mcptasks"
)

func (h *Handler) handleToolsList(w http.ResponseWriter, req *jsonRPCRequest, user *contracts.UserContext, requestID, serverID string, started time.Time) {
	servers := h.visibleServers(user, serverID)
	var tools []map[string]any
	if h.publication != nil {
		for _, binding := range h.publication.document.Tools {
			if descriptor, ok := binding.Descriptor.(map[string]any); ok {
				tools = append(tools, descriptor)
			}
		}
	} else {
		if err := capabilityRoutes(servers, toolRouteKeys).validate("tool"); err != nil {
			h.writeError(w, -32602, err.Error(), req.ID)
			h.auditWriteForServer(requestID, user, serverID, "tool.list", serverID, false, time.Since(started), err.Error())
			return
		}
		for _, snap := range servers {
			for _, tool := range snap.Tools {
				if tool.Name == platformCurrentUserToolName {
					continue
				}
				tools = append(tools, toolDescriptor(tool))
			}
		}

	}
	// Add platform tool.
	tools = append(tools, platformCurrentUserTool())
	if len(servers) > 1 {
		sort.SliceStable(tools, func(i, j int) bool {
			left, _ := tools[i]["name"].(string)
			right, _ := tools[j]["name"].(string)
			return left < right
		})
	}

	h.writeResult(w, req.ID, map[string]any{"tools": tools})
	h.auditWriteForServer(requestID, user, serverID, "tool.list", serverID, true, time.Since(started), "")
}

func (h *Handler) handleToolsCall(w http.ResponseWriter, httpReq *http.Request, req *jsonRPCRequest, user *contracts.UserContext, requestID, serverID string, started time.Time) {
	params, _ := req.Params.(map[string]any)
	toolName, _ := params["name"].(string)

	if toolName == platformCurrentUserToolName {
		publicUser := publicUserContext(user)
		h.writeResult(w, req.ID, map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": mustJSON(publicUser)},
			},
			"structuredContent": publicUser,
		})
		h.auditWrite(requestID, user, "platform.user.current", toolName, true, time.Since(started), "")
		return
	}

	// Find which server owns this tool.
	entry, routeErr := h.findToolOwner(toolName, user, serverID)
	if routeErr != nil {
		h.writeError(w, -32602, routeErr.Error(), req.ID)
		h.auditWriteForServer(requestID, user, serverID, "tool.call", toolName, false, time.Since(started), routeErr.Error())
		return
	}
	if entry == nil {
		h.writeError(w, -32602, fmt.Sprintf("Unknown tool: %s", toolName), req.ID)
		h.auditWriteForServer(requestID, user, serverID, "tool.call", toolName, false, time.Since(started), "unknown tool")
		return
	}
	metricStatus := "error"
	defer func() {
		if h.observeToolCall != nil {
			h.observeToolCall(entry.ID, toolName, metricStatus, time.Since(started))
		}
	}()

	// Check call permission.
	if !h.authorizeCall(w, req, user, entry.ID, toolName, "tool.call", requestID, started) {
		return
	}

	// Forward to downstream.
	ctx, cancel := context.WithTimeout(httpReq.Context(), 5*time.Minute)
	defer cancel()

	params = mcpmeta.DownstreamParams(params, user, requestID)
	if binding := h.publicationBinding(toolName); binding != nil {
		params["name"] = binding.SourceToolName
	}

	// Does this call create a task rather than do the work inline? That decides
	// two things that must not be conflated: the call is pinned to the replica
	// that will hold the task's state, and it is sent with the caller's tasks
	// capability so a task-capable server actually returns a task.
	clientAcceptsTasks := h.clientAcceptsTasks(params)
	createsTask := supportsTaskExtension(entry) && clientAcceptsTasks
	_, requestedV1Task := params["task"]
	if requestedV1Task {
		version := httpReq.Header.Get("Mcp-Protocol-Version")
		if !h.tasks.enabled() || !h.supportsV1TaskCall(entry, params) || version != "" && version != mcptasks.ProtocolVersionV1 {
			h.writeError(w, -32601, "This tool does not support Tasks V1 augmentation", req.ID)
			return
		}
		if err := mcptasks.ValidateWire("v1", "TaskMetadataV1Schema", params["task"]); err != nil {
			h.writeError(w, -32602, "Invalid Tasks V1 metadata: "+err.Error(), req.ID)
			return
		}
		clientAcceptsTasks, createsTask = true, true
	}

	// Backpressure first, then replica selection.
	//
	// The order matters: the admission reservation is handed back only after the
	// replica reservation exists, so a concurrent request never sees a moment in
	// which neither is counted.
	kind := admission.KindSync
	if createsTask {
		kind = admission.KindTask
	}
	var admissionRelease func()
	if h.admission != nil {
		verdict, verdictErr := h.admission.Admit(ctx, entry.ID, kind)
		if verdictErr != nil {
			h.writeError(w, admissionInternalErrorCode, fmt.Sprintf("admission: %s", verdictErr), req.ID)
			return
		}
		if verdict != nil && !verdict.Allowed {
			h.auditAdmissionReject(user, requestID, entry.ID, kind, verdict)
			message := fmt.Sprintf(
				"MCP server %s is saturated (%d/%d in flight); retry in about %dms",
				entry.ID, verdict.InFlight, verdict.Capacity, verdict.RetryAfterMs)
			h.writeErrorData(w, admissionOverloadedErrorCode, message, req.ID, map[string]any{
				"retryable":    true,
				"retryAfterMs": verdict.RetryAfterMs,
				"serverId":     entry.ID,
				"kind":         string(kind),
				"inFlight":     verdict.InFlight,
				"capacity":     verdict.Capacity,
			})
			return
		}
		admissionRelease = verdict.Release
	}

	// A task-creating call is pinned to the replica that will hold its state; a
	// stateless call is spread so the replicas an HPA just added actually receive
	// the traffic they were scaled for.
	podID := ""
	if h.tasks.SelectPod != nil {
		switch {
		case createsTask:
			podID = h.tasks.SelectPod(entry.ID)
		case h.tasks.SpreadStatelessCalls && h.registry.HasRoutableReplicas(entry.ID):
			podID = h.tasks.SelectPod(entry.ID)
		}
	}
	if admissionRelease != nil {
		if podID != "" && h.tasks.ReleasePod != nil {
			// The replica reservation now carries the load.
			admissionRelease()
		} else {
			// A single URL (or disabled spreading) has no replica reservation.
			// Keep admission's slot until the whole call has finished.
			defer admissionRelease()
		}
	}
	if podID != "" && h.tasks.ReleasePod != nil {
		defer h.tasks.ReleasePod(entry.ID, podID)
	}

	result, actualTarget, err := h.registry.RawRequestWithTarget(ctx, entry.ID, registry.RawRequestOptions{
		Method:             "tools/call",
		Params:             params,
		ID:                 req.ID,
		PodID:              podID,
		ClientAcceptsTasks: createsTask,
	})
	if err != nil {
		errMsg := err.Error()
		h.writeDownstreamError(w, err, req.ID)
		h.auditWriteForServer(requestID, user, entry.ID, "tool.call", toolName, false, time.Since(started), errMsg)
		return
	}
	resourceOwner := contracts.LearnedResourceOwner{ServerID: entry.ID, PodID: actualTarget.PodID, TargetID: actualTarget.TargetID}
	if taskResult, ok := result.(map[string]any); ok && taskResult["resultType"] == "task" {
		taskResult = contracts.NormalizeLegacyTaskResult(taskResult)
		if issues := mcptasks.ValidateCreateTaskResult(taskResult); len(issues) > 0 {
			errMsg := "Invalid downstream Tasks result: " + issues[0].Message
			h.writeError(w, -32603, errMsg, req.ID)
			h.auditWriteForServer(requestID, user, entry.ID, "tool.call", toolName, false, time.Since(started), errMsg)
			return
		}
		result = taskResult
	}

	task := contracts.ParseCreateTaskResult(result)
	if _, legacy := supportsTasksV1(entry); legacy {
		if object, ok := result.(map[string]any); ok {
			if _, declared := object["task"]; declared {
				task = contracts.ParseCreateTaskResultV1(result)
				if task == nil {
					h.writeError(w, -32603, "Invalid downstream Tasks V1 result", req.ID)
					return
				}
				clientAcceptsTasks = requestedV1Task
			}
		}
	}
	if task != nil {
		rewritten, errMsg := h.issueTask(entry, task, actualTarget.PodID, clientAcceptsTasks, user)
		if errMsg != "" {
			h.writeError(w, -32600, errMsg, req.ID)
			h.auditWriteForServer(requestID, user, entry.ID, "tool.call", toolName, false, time.Since(started), errMsg)
			return
		}
		// A task result is a tool result, so its resource_link blocks are exactly
		// as routable — and just as absent from resources/list.
		h.rememberLinkedResourcesFrom(ctx, user, resourceOwner, rewritten, h.resourceScope())
		h.writeResult(w, req.ID, h.externalizeDownloads(httpReq, entry, rewritten))
		h.auditWriteForServer(requestID, user, entry.ID, "tool.call", toolName, true, time.Since(started), "")
		metricStatus = "success"
		return
	}

	h.rememberLinkedResourcesFrom(ctx, user, resourceOwner, result, h.resourceScope())
	h.writeResult(w, req.ID, h.externalizeDownloads(httpReq, entry, result))
	h.auditWriteForServer(requestID, user, entry.ID, "tool.call", toolName, true, time.Since(started), "")
	if object, ok := result.(map[string]any); !ok || object["isError"] != true {
		metricStatus = "success"
	}
}

func platformCurrentUserTool() map[string]any {
	return map[string]any{
		"name":        platformCurrentUserToolName,
		"title":       "Get current platform user",
		"description": "Return the platform-resolved user identity for the current MCP request.",
		"inputSchema": map[string]any{
			"type":                 "object",
			"properties":           map[string]any{},
			"additionalProperties": false,
		},
		"annotations": map[string]any{
			"readOnlyHint":    true,
			"destructiveHint": false,
			"idempotentHint":  true,
			"openWorldHint":   false,
		},
	}
}

func publicUserContext(user *contracts.UserContext) map[string]any {
	m := map[string]any{
		"subject":  user.Subject,
		"groups":   user.Groups,
		"roles":    user.Roles,
		"issuer":   user.Issuer,
		"audience": user.Audience,
	}
	if user.Username != "" {
		m["username"] = user.Username
	}
	if user.Email != "" {
		m["email"] = user.Email
	}
	if user.TenantID != "" {
		m["tenantId"] = user.TenantID
	}
	if user.DepartmentID != nil {
		m["departmentId"] = *user.DepartmentID
	}
	if user.DepartmentName != "" {
		m["departmentName"] = user.DepartmentName
	}
	if user.ExpiresAt != nil {
		m["expiresAt"] = *user.ExpiresAt
	}
	return m
}

func mustJSON(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}
