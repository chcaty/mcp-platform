package runtimecontrol

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/mcp-platform/manager/internal/platform"
)

// runtimeControlStream writes the log lines and the final frame of one
// streaming-capable operation.
type runtimeControlStream struct {
	streaming bool
	writer    http.ResponseWriter
	flusher   http.Flusher
	lines     []string
}

// newRuntimeControlStream prepares a stream. A streaming response is NDJSON, so
// the content type is set before any frame is written.
func newRuntimeControlStream(w http.ResponseWriter, streaming bool) *runtimeControlStream {
	stream := &runtimeControlStream{streaming: streaming, writer: w, lines: []string{}}
	if !streaming {
		return stream
	}
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	if flusher, ok := w.(http.Flusher); ok {
		stream.flusher = flusher
	}
	return stream
}

// log records one line of runtime output, forwarding it immediately when the
// client asked for a stream.
func (s *runtimeControlStream) log(line string) {
	s.lines = append(s.lines, line)
	if !s.streaming {
		return
	}
	s.frame(map[string]any{"type": "log", "line": line})
}

// result writes the final successful response.
//
// The operation's own result fields are returned at the top level, exactly like
// the in-process Runtime Control server's return values; the log lines it
// streamed are attached as `logs` when the client did not ask for a stream.
func (s *runtimeControlStream) result(result map[string]any) {
	if s.streaming {
		if result == nil {
			result = map[string]any{}
		}
		s.frame(map[string]any{"type": "result", "result": result})
		return
	}
	payload := make(map[string]any, len(result)+1)
	for key, value := range result {
		payload[key] = value
	}
	if _, exists := payload["logs"]; !exists {
		payload["logs"] = s.lines
	}
	platform.WriteJSON(s.writer, http.StatusOK, payload)
}

// fail writes the final failure response. A stream that already sent frames
// cannot change its status code, so it reports the failure as a final frame.
func (s *runtimeControlStream) fail(err error) {
	slog.Debug("runtime control operation failed", "error", err)
	if s.streaming {
		s.frame(map[string]any{"type": "error", "error": err.Error()})
		return
	}
	platform.WriteJSON(s.writer, http.StatusInternalServerError, map[string]any{"error": err.Error()})
}

// frame writes one NDJSON frame.
func (s *runtimeControlStream) frame(frame map[string]any) {
	encoded, err := json.Marshal(frame)
	if err != nil {
		return
	}
	if _, err := s.writer.Write(append(encoded, '\n')); err != nil {
		return
	}
	if s.flusher != nil {
		s.flusher.Flush()
	}
}
