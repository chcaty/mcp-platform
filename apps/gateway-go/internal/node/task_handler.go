package node

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/authz"
	"github.com/mcp-platform/gateway/internal/mcpmeta"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/gateway/internal/routing"
	"github.com/mcp-platform/gateway/internal/store"
	"github.com/mcp-platform/mcptasks"
)

// handleTaskRequest processes tasks/get, tasks/update, tasks/cancel before
// the MCP handler sees them. Returns nil if the request is not a task method.
func (n *Node) handleTaskRequest(ctx context.Context, body []byte, user *contracts.UserContext, requestID string) []byte {
	if len(body) == 0 {
		return nil
	}

	var rpc struct {
		ID     any             `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(body, &rpc); err != nil {
		return nil
	}
	if rpc.Method != mcptasks.MethodGet && rpc.Method != mcptasks.MethodUpdate && rpc.Method != mcptasks.MethodCancel && rpc.Method != mcptasks.MethodResultV1 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return marshalRPCError(rpc.ID, -32603, err.Error())
	}

	var params map[string]any
	if err := json.Unmarshal(rpc.Params, &params); err != nil {
		return marshalRPCError(rpc.ID, -32602, "Invalid MCP task request")
	}

	taskTokens := n.taskTokenCodec()
	if !taskTokens.Enabled() {
		return marshalRPCError(rpc.ID, -32601, "MCP Tasks extension was not declared")
	}

	validationMethod := rpc.Method
	if validationMethod == mcptasks.MethodResultV1 {
		validationMethod = mcptasks.MethodGet // The task ID params have the same shape.
	}
	if issues := mcptasks.ValidateTaskRequest(validationMethod, params); len(issues) > 0 {
		message := issues[0].Message
		if issues[0].Code == "task-id" {
			message = "Invalid task ID"
		}
		return marshalRPCError(rpc.ID, -32602, message)
	}
	externalTaskID := params["taskId"].(string)

	action := "task.get"
	if rpc.Method == "tasks/update" {
		action = "task.update"
	} else if rpc.Method == "tasks/cancel" {
		action = "task.cancel"
	}

	started := time.Now()
	audit := func(serverID string, allowed bool, message string) {
		if !mcpmeta.IsTaskListenPoll(ctx) {
			n.auditTask(requestID, user, action, serverID, allowed, time.Since(started), message)
		}
	}

	route, err := taskTokens.Decode(externalTaskID, user)
	if err != nil {
		audit("", false, err.Error())
		return marshalRPCError(rpc.ID, -32602, err.Error())
	}
	version := mcpmeta.ProtocolVersion(ctx)
	if route.Kind != "" {
		return marshalRPCError(rpc.ID, -32602, "Invalid task ID")
	}
	if route.Generation == "v1" {
		if version != "" && version != mcptasks.ProtocolVersionV1 {
			return marshalRPCError(rpc.ID, -32602, "Tasks V1 requires protocol 2025-11-25")
		}
		if err := mcptasks.ValidateTaskRequestV1(rpc.Method, params); err != nil {
			return marshalRPCError(rpc.ID, -32602, err.Error())
		}
	} else {
		if rpc.Method == mcptasks.MethodResultV1 {
			return marshalRPCError(rpc.ID, -32601, "tasks/result is only available for Tasks V1")
		}
		if version != "" && version < mcptasks.SpecVersion {
			return marshalRPCError(rpc.ID, -32602, "Tasks V2 requires protocol 2026-07-28")
		}
		if version >= mcptasks.SpecVersion && !mcptasks.HasClientCapability(params) {
			return marshalRPCErrorData(rpc.ID, -32021, "Tasks client capability is required", map[string]any{"requiredCapabilities": mcptasks.ClientCapabilities()})
		}
	}

	grants := n.getGrants()
	if !authz.Allowed(grants, user, route.AuthorizationID, "call") {
		errMsg := fmt.Sprintf("Not authorized to call %s", route.AuthorizationID)
		audit(route.AuditServerID, false, errMsg)
		return marshalRPCError(rpc.ID, -32602, errMsg)
	}

	snap := n.reg.Get(route.SourceServerID)
	if snap == nil || snap.Status != registry.StatusConnected {
		errMsg := fmt.Sprintf("MCP server %s is not connected", route.SourceServerID)
		audit(route.AuditServerID, false, errMsg)
		return marshalRPCError(rpc.ID, -32602, errMsg)
	}
	if route.Generation == "v1" {
		if snap.Protocol == nil || snap.Protocol.NegotiatedVersion != mcptasks.ProtocolVersionV1 {
			return marshalRPCError(rpc.ID, -32602, "Downstream Tasks protocol changed")
		}
		capabilities, err := mcptasks.ReadServerTaskCapabilitiesV1(snap.Protocol.Capabilities)
		if err != nil || rpc.Method == mcptasks.MethodCancel && !mcptasks.HasTaskCancelCapabilityV1(capabilities) {
			return marshalRPCError(rpc.ID, -32601, "Downstream Tasks method is not supported")
		}
	}

	ts := n.taskStore()

	var record *contracts.TaskRecord
	if ts != nil {
		record, _ = ts.Get(ctx, route.RecordKey(), route.SourceServerID)
	}
	// Task IDs can be local to a replica. A row for another replica cannot
	// authorize, answer, or record this signed route's task.
	if record != nil && route.PodID != "" && record.PodID != route.PodID {
		record = nil
		ts = nil
	}
	if err := ctx.Err(); err != nil {
		return marshalRPCError(rpc.ID, -32603, err.Error())
	}

	if record != nil {
		expectedHash := routing.TaskOwnerHash(user)
		if record.OwnerHash != expectedHash {
			audit(route.AuditServerID, false, "Task not found")
			return marshalRPCError(rpc.ID, -32602, "Task not found")
		}
	}

	podID := route.PodID
	if record != nil {
		if podID == "" {
			podID = record.PodID // Tokens issued before replica pinning lived in the store.
		}
	}

	if podID != "" && n.reg.ClientFor(route.SourceServerID, podID) == nil {
		if ts != nil {
			ts.UpdateStatus(ctx, route.RecordKey(), route.SourceServerID, store.TaskStoreUpdate{
				Status: contracts.TaskStatusFailed,
				Error:  fmt.Sprintf("MCP replica %s is no longer available", podID),
			})
		}
		errMsg := fmt.Sprintf("MCP server %s replica %s is no longer available", route.SourceServerID, podID)
		audit(route.AuditServerID, false, errMsg)
		return marshalRPCError(rpc.ID, -32000, errMsg)
	}

	// Only a get snapshot can answer get. Mutation ACKs and operation results
	// are different wire shapes, even when they concern the same terminal task.
	if rpc.Method == mcptasks.MethodGet && record != nil && contracts.IsTerminalTaskStatus(record.Status) && record.Result != nil {
		if resultMap, ok := record.Result.(map[string]any); ok {
			status, _ := resultMap["status"].(string)
			valid := true
			if route.Generation == "v1" {
				valid = mcptasks.ValidateWire("v1", "GetTaskResultV1Schema", resultMap) == nil
			} else if version >= mcptasks.SpecVersion {
				valid = mcptasks.ValidateWire("v2", "GetTaskResultV2Schema", resultMap) == nil
			}
			if valid && contracts.NormalizeTaskStatus(status) == contracts.NormalizeTaskStatus(record.Status) {
				resp := make(map[string]any, len(resultMap)+1)
				for k, v := range resultMap {
					resp[k] = v
				}
				resp["taskId"] = externalTaskID
				audit(route.AuditServerID, true, "")
				return marshalRPCResult(rpc.ID, resp)
			}
		}
	}

	// Forward to downstream: the platform identity goes into `_meta` exactly as it
	// does on the other forwarding paths (mcpmeta), and the route's own downstream
	// task id is added on top.
	downstreamParams := mcpmeta.DownstreamParams(params, user, requestID)
	downstreamParams["taskId"] = route.DownstreamTaskID

	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	result, err := n.reg.RawRequestWith(ctx, route.SourceServerID, registry.RawRequestOptions{
		Method:             rpc.Method,
		Params:             downstreamParams,
		ID:                 rpc.ID,
		PodID:              podID,
		ClientAcceptsTasks: true,
	})
	if err != nil {
		errMsg := err.Error()
		audit(route.AuditServerID, false, errMsg)
		code := -32603
		if rpcErr, ok := err.(*registry.RPCError); ok {
			code = rpcErr.Code
			return marshalRPCErrorData(rpc.ID, code, errMsg, rpcErr.Data)
		}
		return marshalRPCError(rpc.ID, code, errMsg)
	}

	if resultMap, ok := result.(map[string]any); ok {
		resultMap = contracts.NormalizeLegacyTaskResult(resultMap)
		if route.Generation != "v1" && version >= mcptasks.SpecVersion {
			name := map[string]string{mcptasks.MethodGet: "GetTaskResultV2Schema", mcptasks.MethodUpdate: "UpdateTaskResultV2Schema", mcptasks.MethodCancel: "CancelTaskResultV2Schema"}[rpc.Method]
			if err := mcptasks.ValidateWire("v2", name, resultMap); err != nil {
				return marshalRPCError(rpc.ID, -32603, "Invalid downstream Tasks V2 result: "+err.Error())
			}
			if rpc.Method == mcptasks.MethodGet && resultMap["taskId"] != route.DownstreamTaskID {
				return marshalRPCError(rpc.ID, -32603, "Downstream returned a different task ID")
			}
		}
		if route.Generation == "v1" {
			name := map[string]string{mcptasks.MethodGet: "GetTaskResultV1Schema", mcptasks.MethodCancel: "CancelTaskResultV1Schema", mcptasks.MethodResultV1: "TaskResultV1Schema"}[rpc.Method]
			if err := mcptasks.ValidateWire("v1", name, resultMap); err != nil {
				return marshalRPCError(rpc.ID, -32603, "Invalid downstream Tasks V1 result: "+err.Error())
			}
			if rpc.Method != mcptasks.MethodResultV1 && resultMap["taskId"] != route.DownstreamTaskID {
				return marshalRPCError(rpc.ID, -32603, "Downstream returned a different task ID")
			}
		}
		responseMap := make(map[string]any, len(resultMap))
		for k, v := range resultMap {
			responseMap[k] = v
		}
		if rpc.Method != mcptasks.MethodResultV1 {
			responseMap["taskId"] = externalTaskID
			if _, has := resultMap["taskId"]; !has {
				delete(responseMap, "taskId") // ACKs have no task ID.
			}
		}
		// Keep observed active and terminal states so load accounting includes
		// input_required. The store prevents stale polls from reviving a terminal task.
		if status, _ := responseMap["status"].(string); rpc.Method != mcptasks.MethodResultV1 && contracts.IsTaskStatus(status) {
			unchangedListenPoll := mcpmeta.IsTaskListenPoll(ctx) && record != nil &&
				contracts.NormalizeTaskStatus(record.Status) == contracts.NormalizeTaskStatus(status) &&
				reflect.DeepEqual(record.Result, responseMap)
			if !unchangedListenPoll {
				n.recordTaskStatus(ctx, ts, *route, contracts.NormalizeTaskStatus(status), responseMap)
			}
		} else if rpc.Method == "tasks/cancel" && contracts.IsTaskCompletionAck(responseMap) && (record == nil || !contracts.IsTerminalTaskStatus(record.Status)) {
			// An ACK ends active-load accounting but is not a get snapshot.
			// Legacy callers retain their task-shaped cancellation cache. Current
			// V2 callers fetch the actual snapshot from the downstream, whose TTL
			// and timestamps cannot be recovered from the platform retention row.
			var cached map[string]any
			if version == "" {
				cached = cancelledTaskResult(record, *route)
			}
			n.recordTaskStatus(ctx, ts, *route, contracts.TaskStatusCancelled, cached)
		}
		audit(route.AuditServerID, true, "")
		return marshalRPCResult(rpc.ID, responseMap)
	}
	if route.Generation == "v1" || version >= mcptasks.SpecVersion {
		return marshalRPCError(rpc.ID, -32603, "Downstream Tasks result must be an object")
	}

	audit(route.AuditServerID, true, "")
	return marshalRPCResult(rpc.ID, result)
}

// recordTaskStatus writes the observed status of a forwarded task reply into
// the shared store and refreshes the per-replica load view.
//
// A non-nil result must be a get snapshot. Nil records a status transition
// without inventing a downstream snapshot from a statusless acknowledgement.
//
// A task that just ended frees capacity, and the replica selector weights the
// cluster-wide per-replica counts this refreshes: waiting for the next snapshot
// to notice would keep steering work away from a replica that is already idle.
// Without a shared store the refresh is skipped (a per-process store only knows
// this replica's tasks, which inFlight already counts).
func (n *Node) recordTaskStatus(ctx context.Context, ts store.TaskStore, route routing.TaskRoute, status string, result map[string]any) {
	if ts == nil {
		return
	}
	var storedResult any
	if result != nil {
		storedResult = result
	}
	if err := ts.UpdateStatus(ctx, route.RecordKey(), route.SourceServerID, store.TaskStoreUpdate{
		Status: status,
		Result: storedResult,
	}); err != nil {
		slog.Warn("could not record task status", "server", route.SourceServerID, "task", route.DownstreamTaskID, "error", err)
		return
	}
	n.refreshPodLoads(ctx)
	n.signalTaskChange()
}

// cancelledTaskResult preserves the historical platform response for callers
// without a protocol-version header. It is not the current V2 wire snapshot:
// its lifetime and timestamps reflect platform bookkeeping, so current requests
// must obtain the authoritative get response from the downstream.
func cancelledTaskResult(record *contracts.TaskRecord, route routing.TaskRoute) map[string]any {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result := map[string]any{
		"taskId":        route.DownstreamTaskID,
		"status":        contracts.TaskStatusCancelled,
		"createdAt":     now,
		"lastUpdatedAt": now,
		"ttlMs":         nil,
	}
	if record == nil {
		return result
	}
	if record.CreatedAt != "" {
		result["createdAt"] = record.CreatedAt
	}
	if record.UpdatedAt != "" {
		result["lastUpdatedAt"] = record.UpdatedAt
	} else {
		result["lastUpdatedAt"] = result["createdAt"]
	}
	result["ttlMs"] = recordLifetimeMillis(record)
	return result
}

// recordLifetimeMillis recovers a task record's ttlMs: how long the record was
// allowed to live, as ExpiresAt - CreatedAt. It reports nil (a JSON null, which
// the extension's schema allows) when either timestamp is unusable, and never a
// negative lifetime.
func recordLifetimeMillis(record *contracts.TaskRecord) any {
	createdMs, createdOK := contracts.ParseTimestampMillis(record.CreatedAt)
	expiresMs, expiresOK := contracts.ParseTimestampMillis(record.ExpiresAt)
	if !createdOK || !expiresOK {
		return nil
	}
	if expiresMs <= createdMs {
		return int64(0)
	}
	return expiresMs - createdMs
}

// sweepTaskOrphans fails tasks of servers that stayed absent from snapshots.
func (n *Node) sweepTaskOrphans(ctx context.Context) {
	ts := n.taskStore()
	if ts == nil || n.cfg.TaskOrphanGrace <= 0 {
		return
	}

	n.mu.Lock()
	orphans := make(map[string]time.Time, len(n.taskOrphans))
	for id, t := range n.taskOrphans {
		orphans[id] = t
	}
	n.mu.Unlock()

	now := time.Now()
	for id, missingSince := range orphans {
		// Republished? Clear the orphan mark.
		if n.reg.Get(id) != nil {
			n.mu.Lock()
			delete(n.taskOrphans, id)
			n.mu.Unlock()
			continue
		}
		if now.Sub(missingSince) < n.cfg.TaskOrphanGrace {
			continue
		}
		failed, err := ts.FailTasksForServer(ctx, id,
			fmt.Sprintf("MCP server %s is no longer deployed", id))
		if err != nil {
			slog.Warn("failed to close out orphan tasks", "server", id, "error", err)
			continue
		}
		n.mu.Lock()
		delete(n.taskOrphans, id)
		n.mu.Unlock()
		if failed > 0 {
			slog.Warn("marked orphan tasks failed", "server", id, "count", failed,
				"grace_ms", n.cfg.TaskOrphanGrace.Milliseconds())
		}
	}
}

func (n *Node) auditTask(requestID string, user *contracts.UserContext, action, serverID string, allowed bool, duration time.Duration, errMsg string) {
	durMs := duration.Milliseconds()
	n.auditWriter.Write(&contracts.AuditEvent{
		RequestID:  requestID,
		Subject:    user.Subject,
		Username:   user.Username,
		Action:     action,
		ServerID:   serverID,
		Target:     "task",
		Allowed:    allowed,
		DurationMs: &durMs,
		Error:      errMsg,
	})
}

// --- JSON-RPC marshalling ---

func marshalRPCResult(id any, result any) []byte {
	resp := map[string]any{"jsonrpc": "2.0", "id": id, "result": result}
	data, _ := json.Marshal(resp)
	return data
}

func marshalRPCError(id any, code int, message string) []byte {
	return marshalRPCErrorData(id, code, message, nil)
}

func marshalRPCErrorData(id any, code int, message string, errorData any) []byte {
	rpcError := map[string]any{"code": code, "message": message}
	if errorData != nil {
		rpcError["data"] = errorData
	}
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   rpcError,
	}
	data, _ := json.Marshal(resp)
	return data
}
