package runtimecontrol

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/mcp-platform/manager/internal/platform"
)

// runtimeControlOperation resolves the operation a request names, from the
// trailing path segment first and then from the body's `op`/`operation` member.
func runtimeControlOperation(path string, body map[string]any) string {
	if trimmed := strings.Trim(path, "/"); trimmed != "" {
		segments := strings.Split(trimmed, "/")
		if operation := normalizeRuntimeControlOperation(segments[len(segments)-1]); operation != "" {
			return operation
		}
	}
	for _, key := range []string{"op", "operation"} {
		raw, ok := body[key].(string)
		if !ok {
			continue
		}
		if operation := normalizeRuntimeControlOperation(raw); operation != "" {
			return operation
		}
	}
	return ""
}

// normalizeRuntimeControlOperation maps a path segment or `op` value (camel,
// kebab or snake case) to a canonical operation name.
func normalizeRuntimeControlOperation(raw string) string {
	switch strings.ToLower(strings.NewReplacer("-", "", "_", "").Replace(raw)) {
	case "deploy":
		return runtimeControlOpDeploy
	case "remove":
		return runtimeControlOpRemove
	case "status":
		return runtimeControlOpStatus
	case "logs":
		return runtimeControlOpLogs
	case "listpods":
		return runtimeControlOpListPods
	case "build":
		return runtimeControlOpBuild
	case "probebuilder":
		return runtimeControlOpProbeBuilder
	}
	return ""
}

// wantsRuntimeControlStream reports whether the client asked for NDJSON frames.
func wantsRuntimeControlStream(r *http.Request) bool {
	if strings.Contains(r.Header.Get("Accept"), "application/x-ndjson") {
		return true
	}
	switch strings.ToLower(r.URL.Query().Get("stream")) {
	case "1", "true", "ndjson":
		return true
	}
	return false
}

// decodeRuntimeControlRequest decodes a JSON object into a typed request.
func decodeRuntimeControlRequest(request map[string]any, target any) error {
	raw, err := json.Marshal(request)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}

// runtimeControlString reads one string member of a request object.
func runtimeControlString(request map[string]any, key string) string {
	value, _ := request[key].(string)
	return value
}

// writeRuntimeControlBadRequest reports a malformed or incomplete request.
func writeRuntimeControlBadRequest(w http.ResponseWriter, err error) {
	platform.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
}

// writeRuntimeControlUnavailable reports that the requested plane is not
// configured on this Manager.
func writeRuntimeControlUnavailable(w http.ResponseWriter, what string) {
	platform.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": what + " is not configured"})
}

// writeRuntimeControlDriverError reports a failed runtime or build operation.
func writeRuntimeControlDriverError(w http.ResponseWriter, operation string, err error) {
	slog.Debug("runtime control operation failed", "operation", operation, "error", err)
	platform.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
}
