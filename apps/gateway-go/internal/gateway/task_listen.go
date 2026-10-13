package gateway

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

const (
	taskListenPollInterval = time.Second
	taskListenHeartbeat    = 15 * time.Second
	taskListenLifetime     = 2 * time.Minute
	taskListenGetTimeout   = 3 * time.Second
)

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
		if h.tasks.OnListenRead != nil {
			h.tasks.OnListenRead(issue != nil)
		}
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
				if h.tasks.OnListenRead != nil {
					h.tasks.OnListenRead(issue != nil)
				}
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
