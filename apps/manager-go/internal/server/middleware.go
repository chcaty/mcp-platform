package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/mcp-platform/manager/internal/foundation/httpx"
)

// --- Authorization -------------------------------------------------------

// authorizeControl enforces the control-plane credential on the internal
// endpoints. The comparison is constant-time and fails closed: a Manager
// configured without a control token rejects the request rather than exposing
// the snapshot.
func (s *Server) authorizeControl(w http.ResponseWriter, r *http.Request) bool {
	if httpx.ValidInternalToken(r, s.config.ControlToken) {
		return true
	}
	httpx.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "Invalid control-plane credential"})
	return false
}

// authorizeInternalService enforces the internal service credential on the
// service-registration endpoint. The token is separate from the control token so
// a component that may register routes cannot read the whole snapshot.
func (s *Server) authorizeInternalService(w http.ResponseWriter, r *http.Request) bool {
	if strings.TrimSpace(s.config.InternalServiceToken) == "" {
		httpx.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Internal service registration is not configured"})
		return false
	}
	if httpx.ValidInternalToken(r, s.config.InternalServiceToken) {
		return true
	}
	httpx.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "Invalid internal service token"})
	return false
}

// logRequests records one line per request with its status and duration.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		s.logger.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", recorder.status,
			"bytes", recorder.bytes,
			"durationMs", time.Since(started).Milliseconds(),
		)
	})
}

// statusRecorder captures the status code and body size of one response.
type statusRecorder struct {
	http.ResponseWriter
	status  int
	bytes   int
	written bool
}

// WriteHeader records the status code once.
func (r *statusRecorder) WriteHeader(status int) {
	if r.written {
		return
	}
	r.written = true
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// Write records the response body size, defaulting the status to 200.
func (r *statusRecorder) Write(data []byte) (int, error) {
	if !r.written {
		r.WriteHeader(http.StatusOK)
	}
	written, err := r.ResponseWriter.Write(data)
	r.bytes += written
	return written, err
}

// Flush keeps the SSE stream working through the recording wrapper.
func (r *statusRecorder) Flush() {
	if flusher, ok := r.ResponseWriter.(http.Flusher); ok {
		if !r.written {
			r.WriteHeader(http.StatusOK)
		}
		flusher.Flush()
	}
}
