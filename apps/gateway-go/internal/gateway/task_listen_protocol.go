package gateway

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/mcp-platform/mcptasks"
)

const maxTaskListenIDs = 8

const subscriptionIDMetaKey = "io.modelcontextprotocol/subscriptionId"

type taskListenProblem struct {
	code    int
	message string
	data    map[string]any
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
