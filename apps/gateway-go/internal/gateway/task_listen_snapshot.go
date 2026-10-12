package gateway

import (
	"context"
	"encoding/json"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/mcpmeta"
	"github.com/mcp-platform/mcptasks"
)

func (h *Handler) taskListenSnapshot(
	ctx context.Context,
	listenParams map[string]any,
	user *contracts.UserContext,
	requestID string,
	serverID string,
	taskID string,
) (map[string]any, *taskListenProblem) {
	getParams := map[string]any{"taskId": taskID, "_meta": listenParams["_meta"]}
	params, err := json.Marshal(getParams)
	if err != nil {
		return nil, &taskListenProblem{code: -32603, message: "Could not encode task request"}
	}
	if problem := h.taskRequestScope(mcptasks.MethodGet, params, user, serverID); problem != "" {
		return nil, &taskListenProblem{code: -32602, message: problem}
	}
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": "task-listen-check", "method": mcptasks.MethodGet, "params": getParams,
	})
	if err != nil {
		return nil, &taskListenProblem{code: -32603, message: "Could not encode task request"}
	}
	ctx = mcpmeta.WithTaskListenPoll(mcpmeta.WithProtocolVersion(ctx, mcptasks.SpecVersion))
	ctx, cancel := context.WithTimeout(ctx, taskListenGetTimeout)
	defer cancel()
	response := h.taskHandler(ctx, body, user, requestID)
	var envelope struct {
		Result map[string]any `json:"result"`
		Error  *struct {
			Code    int            `json:"code"`
			Message string         `json:"message"`
			Data    map[string]any `json:"data"`
		} `json:"error"`
	}
	if err := json.Unmarshal(response, &envelope); err != nil {
		return nil, &taskListenProblem{code: -32603, message: "Could not read task state"}
	}
	if envelope.Error != nil {
		return nil, &taskListenProblem{
			code: envelope.Error.Code, message: envelope.Error.Message, data: envelope.Error.Data,
		}
	}
	if envelope.Result == nil || mcptasks.ValidateWire("v2", "GetTaskResultV2Schema", envelope.Result) != nil {
		return nil, &taskListenProblem{code: -32603, message: "Invalid task state"}
	}
	return envelope.Result, nil
}

func (h *Handler) auditTaskListen(requestID string, user *contracts.UserContext, allowed bool, duration time.Duration, message string) {
	if h.audit != nil {
		h.auditWrite(requestID, user, "task.listen", "task", allowed, duration, message)
	}
}
