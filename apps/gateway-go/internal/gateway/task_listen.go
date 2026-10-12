package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/mcpmeta"
	"github.com/mcp-platform/mcptasks"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

const (
	maxTaskListenIDs       = 8
	taskListenPollInterval = time.Second
	taskListenHeartbeat    = 15 * time.Second
	taskListenLifetime     = 2 * time.Minute
	taskListenGetTimeout   = 3 * time.Second
)

const subscriptionIDMetaKey = "io.modelcontextprotocol/subscriptionId"

type taskListenProblem struct {
	code    int
	message string
	data    map[string]any
}

type watchedTask struct {
	id       string
	lastHash [sha256.Size]byte
	nextPoll time.Time
}

// serveTaskListen intercepts only task subscriptions. Other subscriptions keep
// the SDK's ordinary filter and notification handling.
func (h *Handler) serveTaskListen(
	w http.ResponseWriter,
	r *http.Request,
	user *contracts.UserContext,
	requestID string,
	serverID string,
	request *jsonrpc.Request,
) bool {
	started := time.Now()
	if request.Method != "subscriptions/listen" {
		return false
	}
	var params map[string]any
	if err := json.Unmarshal(request.Params, &params); err != nil {
		return false // The SDK reports invalid request parameters.
	}
	filter, _ := params["notifications"].(map[string]any)
	rawIDs, hasTaskIDs := filter["taskIds"]
	if !hasTaskIDs {
		return false
	}
	listenID := request.ID.Raw()
	if !request.ID.IsValid() {
		h.writeError(w, -32600, "Task subscriptions require a request ID", listenID)
		return true
	}
	ids, problem := validateTaskListen(r, params, rawIDs)
	if problem != nil {
		h.auditTaskListen(requestID, user, false, time.Since(started), problem.message)
		h.writeErrorData(w, problem.code, problem.message, listenID, problem.data)
		return true
	}
	if !h.tasks.enabled() || h.taskHandler == nil {
		h.auditTaskListen(requestID, user, false, time.Since(started), "Task subscriptions are unavailable")
		h.writeError(w, -32601, "Task subscriptions are unavailable", listenID)
		return true
	}
	if h.tasks.AcquireListen != nil {
		release, ok := h.tasks.AcquireListen()
		if !ok {
			h.auditTaskListen(requestID, user, false, time.Since(started), "Too many task subscriptions")
			h.writeError(w, -32000, "Too many task subscriptions", listenID)
			return true
		}
		defer release()
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		h.writeError(w, -32603, "Streaming is unavailable", listenID)
		return true
	}

	// Resolve every task before acknowledging any of them. This keeps an invalid
	// or foreign ID from disclosing whether another subscribed task exists.
	initial := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		snapshot, issue := h.taskListenSnapshot(r.Context(), params, user, requestID, serverID, id)
		if issue != nil {
			h.auditTaskListen(requestID, user, false, time.Since(started), issue.message)
			h.writeErrorData(w, issue.code, issue.message, listenID, issue.data)
			return true
		}
		initial = append(initial, snapshot)
	}
	if r.Context().Err() != nil {
		return true
	}
	if h.taskListenStopped() {
		h.writeError(w, -32000, "Task subscription policy changed", listenID)
		return true
	}
	h.auditTaskListen(requestID, user, true, time.Since(started), "")

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	ack := map[string]any{
		"jsonrpc": "2.0", "method": "notifications/subscriptions/acknowledged",
		"params": map[string]any{
			"_meta":         map[string]any{subscriptionIDMetaKey: listenID},
			"notifications": map[string]any{"taskIds": ids},
		},
	}
	if err := writeTaskSSE(w, flusher, ack); err != nil {
		return true
	}

	active := make([]watchedTask, 0, len(ids))
	for i, id := range ids {
		if r.Context().Err() != nil {
			return true
		}
		if h.taskListenStopped() {
			writeTaskListenResult(w, flusher, listenID)
			return true
		}
		status, hash, err := writeTaskStatusSSE(w, flusher, listenID, initial[i])
		if err != nil {
			return true
		}
		if !contracts.IsTerminalTaskStatus(status) {
			active = append(active, watchedTask{
				id: id, lastHash: hash, nextPoll: time.Now().Add(taskListenDelay(initial[i])),
			})
		}
	}

	poll := time.NewTicker(taskListenPollInterval)
	defer poll.Stop()
	heartbeat := time.NewTicker(taskListenHeartbeat)
	defer heartbeat.Stop()
	lifetime := time.NewTimer(taskListenLifetime)
	defer lifetime.Stop()
	for len(active) > 0 {
		select {
		case <-h.tasks.ListenStop:
			writeTaskListenResult(w, flusher, listenID)
			return true
		case <-h.tasks.PolicyStop:
			writeTaskListenResult(w, flusher, listenID)
			return true
		case <-r.Context().Done():
			return true
		case <-lifetime.C:
			writeTaskListenResult(w, flusher, listenID)
			return true
		case <-heartbeat.C:
			if r.Context().Err() != nil {
				return true
			}
			if h.taskListenStopped() {
				writeTaskListenResult(w, flusher, listenID)
				return true
			}
			if _, err := w.Write([]byte(": keepalive\n\n")); err != nil {
				return true
			}
			flusher.Flush()
		case now := <-poll.C:
			for i := 0; i < len(active); {
				if now.Before(active[i].nextPoll) {
					i++
					continue
				}
				snapshot, issue := h.taskListenSnapshot(r.Context(), params, user, requestID, serverID, active[i].id)
				if issue != nil {
					return true // The client can recover the latest state with tasks/get.
				}
				if r.Context().Err() != nil {
					return true
				}
				if h.taskListenStopped() {
					writeTaskListenResult(w, flusher, listenID)
					return true
				}
				status, hash, err := taskStatusFingerprint(snapshot)
				if err != nil {
					return true
				}
				if hash != active[i].lastHash {
					if _, _, err := writeTaskStatusSSE(w, flusher, listenID, snapshot); err != nil {
						return true
					}
					active[i].lastHash = hash
				}
				if contracts.IsTerminalTaskStatus(status) {
					active = append(active[:i], active[i+1:]...)
					continue
				}
				active[i].nextPoll = time.Now().Add(taskListenDelay(snapshot))
				i++
			}
		}
	}
	writeTaskListenResult(w, flusher, listenID)
	return true
}

func (h *Handler) taskListenStopped() bool {
	select {
	case <-h.tasks.ListenStop:
		return true
	case <-h.tasks.PolicyStop:
		return true
	default:
		return false
	}
}

func validateTaskListen(r *http.Request, params map[string]any, rawIDs any) ([]string, *taskListenProblem) {
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		return nil, &taskListenProblem{code: -32600, message: "Task subscriptions require application/json"}
	}
	if r.Header.Get("Mcp-Protocol-Version") != mcptasks.SpecVersion ||
		r.Header.Get("Mcp-Method") != "subscriptions/listen" {
		return nil, &taskListenProblem{code: -32600, message: "Task subscriptions require MCP 2026-07-28 headers"}
	}
	meta, _ := params["_meta"].(map[string]any)
	if meta["io.modelcontextprotocol/protocolVersion"] != mcptasks.SpecVersion {
		return nil, &taskListenProblem{code: -32600, message: "Task subscriptions require MCP 2026-07-28"}
	}
	if !strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream") {
		return nil, &taskListenProblem{code: -32600, message: "Task subscriptions require text/event-stream"}
	}
	if !mcptasks.HasClientCapability(params) {
		return nil, &taskListenProblem{
			code: mcptasks.MissingCapabilityCode, message: "Missing required client capability",
			data: mcptasks.MissingCapabilityErrorData(),
		}
	}
	values, ok := rawIDs.([]any)
	if !ok || len(values) == 0 || len(values) > maxTaskListenIDs {
		return nil, &taskListenProblem{code: -32602, message: "Expected 1 to 8 task IDs"}
	}
	ids := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		id, ok := value.(string)
		if !ok || id == "" || seen[id] {
			return nil, &taskListenProblem{code: -32602, message: "Invalid or duplicate task ID"}
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}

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

func taskStatusParams(snapshot map[string]any, listenID any) map[string]any {
	params := make(map[string]any, len(snapshot))
	for key, value := range snapshot {
		if key != "resultType" {
			params[key] = value
		}
	}
	meta := map[string]any{subscriptionIDMetaKey: listenID}
	if existing, ok := params["_meta"].(map[string]any); ok {
		for key, value := range existing {
			meta[key] = value
		}
		meta[subscriptionIDMetaKey] = listenID
	}
	params["_meta"] = meta
	return params
}

func taskStatusFingerprint(snapshot map[string]any) (string, [sha256.Size]byte, error) {
	status, _ := snapshot["status"].(string)
	content, err := json.Marshal(snapshot)
	if err != nil {
		return "", [sha256.Size]byte{}, err
	}
	return status, sha256.Sum256(content), nil
}

func writeTaskStatusSSE(
	w http.ResponseWriter,
	flusher http.Flusher,
	listenID any,
	snapshot map[string]any,
) (string, [sha256.Size]byte, error) {
	status, hash, err := taskStatusFingerprint(snapshot)
	if err != nil {
		return "", hash, err
	}
	message := map[string]any{
		"jsonrpc": "2.0", "method": mcptasks.NotificationMethod,
		"params": taskStatusParams(snapshot, listenID),
	}
	return status, hash, writeTaskSSE(w, flusher, message)
}

func writeTaskSSE(w http.ResponseWriter, flusher http.Flusher, message any) error {
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: message\ndata: %s\n\n", data); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func writeTaskListenResult(w http.ResponseWriter, flusher http.Flusher, listenID any) {
	_ = writeTaskSSE(w, flusher, map[string]any{
		"jsonrpc": "2.0", "id": listenID,
		"result": map[string]any{
			"resultType": "complete",
			"_meta":      map[string]any{subscriptionIDMetaKey: listenID},
		},
	})
}

func taskListenDelay(snapshot map[string]any) time.Duration {
	interval, ok := snapshot["pollIntervalMs"].(float64)
	if !ok || interval < 2000 {
		return 2 * time.Second
	}
	if interval >= 30000 {
		return 30 * time.Second
	}
	return time.Duration(interval) * time.Millisecond
}
