package node

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/authz"
	"github.com/mcp-platform/gateway/internal/mcpmeta"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/gateway/internal/taskstore"
	"github.com/mcp-platform/gateway/internal/tasktoken"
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
	version := mcpmeta.ProtocolVersion(ctx)
	if version >= mcptasks.SpecVersion && (rpc.Method == mcptasks.MethodResultV1 || rpc.Method == mcptasks.MethodListV1) {
		return marshalRPCError(rpc.ID, -32601, "Tasks V1 method is not available in Tasks V2")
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
	if version >= mcptasks.SpecVersion && !mcptasks.HasClientCapability(params) {
		return marshalRPCErrorData(rpc.ID, mcptasks.MissingCapabilityCode, "Tasks client capability is required", mcptasks.MissingCapabilityErrorData())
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
	}

	grants := n.getGrants()
	if !authz.Allowed(grants, user, route.AuthorizationID, "call") {
		errMsg := fmt.Sprintf("Not authorized to call %s", route.AuthorizationID)
		audit(route.AuditServerID, false, errMsg)
		return marshalRPCError(rpc.ID, -32602, errMsg)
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
		expectedHash := tasktoken.OwnerHash(user)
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

	// After checking grants, owner and replica, a stored terminal snapshot can
	// survive a rollout even when the original Pod is no longer reachable.
	responseFormat := taskResponseFor(rpc.Method, version, route.Generation)
	if snapshot := responseFormat.cachedSnapshot(record, externalTaskID); snapshot != nil {
		audit(route.AuditServerID, true, "")
		return marshalRPCResult(rpc.ID, snapshot)
	}

	snap := n.reg.Get(route.SourceServerID)
	if snap == nil || snap.Status != registry.StatusConnected {
		errMsg := fmt.Sprintf("MCP server %s is not connected", route.SourceServerID)
		audit(route.AuditServerID, false, errMsg)
		return marshalRPCError(rpc.ID, -32602, errMsg)
	}
	if podID != "" && n.reg.ClientFor(route.SourceServerID, podID) == nil {
		if ts != nil {
			ts.UpdateStatus(ctx, route.RecordKey(), route.SourceServerID, taskstore.Update{
				Status: contracts.TaskStatusFailed,
				Error:  fmt.Sprintf("MCP replica %s is no longer available", podID),
			})
		}
		errMsg := fmt.Sprintf("MCP server %s replica %s is no longer available", route.SourceServerID, podID)
		audit(route.AuditServerID, false, errMsg)
		return marshalRPCError(rpc.ID, -32000, errMsg)
	}
	if route.TargetID == "" && podID == "" {
		errMsg := "Legacy task target cannot be verified; create a new task"
		audit(route.AuditServerID, false, errMsg)
		return marshalRPCError(rpc.ID, -32000, errMsg)
	}
	if route.TargetID != "" && route.TargetID != tasktoken.TargetID(snap.Config.ToRouteServerEntry(), podID, snap.Config.CapabilityRevision) {
		errMsg := "MCP task runtime target changed"
		audit(route.AuditServerID, false, errMsg)
		return marshalRPCError(rpc.ID, -32000, errMsg)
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

	reply, err := responseFormat.fromDownstream(result, route.DownstreamTaskID, externalTaskID)
	if err != nil {
		return marshalRPCError(rpc.ID, -32603, err.Error())
	}
	n.recordTaskStatus(ctx, ts, *route, record, reply)
	audit(route.AuditServerID, true, "")
	return marshalRPCResult(rpc.ID, reply.value)
}
