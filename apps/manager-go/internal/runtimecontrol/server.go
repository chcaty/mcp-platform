// Package runtimecontrol serves the Runtime Agent's private HTTP protocol.
package runtimecontrol

import (
	"context"
	"errors"
	"net/http"

	"github.com/mcp-platform/manager/internal/httpx"
	"github.com/mcp-platform/manager/internal/runtime"
)

// BuildExecutor is the image-build port the Runtime Agent drives.
type BuildExecutor interface {
	// Probe reports whether the configured builder is usable.
	Probe(ctx context.Context) (map[string]any, error)
	// Build executes one build request, streaming output through onLog.
	Build(ctx context.Context, request map[string]any, onLog func(string)) (map[string]any, error)
}

// Options configures the Runtime Control endpoint.
type Options struct {
	// Token guards the endpoint (X-MCP-Platform-Token or Bearer).
	Token string
	// Driver performs the runtime operations the Runtime Agent requests.
	Driver runtime.Driver
	// Builder executes image builds on behalf of the Runtime Agent.
	Builder BuildExecutor
	// Namespace is the desired Kubernetes namespace.
	Namespace string
}

// Server serves the Runtime Agent's control protocol.
//
// Every request is authenticated with the configured internal token; the
// endpoint fails closed, so a server constructed without a token rejects every
// request rather than exposing the execution plane. Operations are dispatched
// from the trailing path segment (`/internal/runtime-control/deploy`,
// `/internal/runtime-control/list-pods`, ...) or, for a bare endpoint path, from
// the request's `op` member.
//
// `deploy` and `build` stream their log lines as NDJSON frames
// (`{"type":"log","line":...}` then `{"type":"result","result":{...}}`) when the
// client asks for `Accept: application/x-ndjson` (or `?stream=1`); otherwise
// they answer once with the operation's result fields and a `logs` member.
// Every other operation answers once with its own result shape.
type Server struct {
	token     string
	driver    runtime.Driver
	builder   BuildExecutor
	namespace string
}

// Runtime Control operations, as they appear in a request path or `op` member.
const (
	runtimeControlOpDeploy       = "deploy"
	runtimeControlOpRemove       = "remove"
	runtimeControlOpStatus       = "status"
	runtimeControlOpLogs         = "logs"
	runtimeControlOpListPods     = "listPods"
	runtimeControlOpBuild        = "build"
	runtimeControlOpProbeBuilder = "probeBuilder"
)

// New creates a Runtime Control endpoint.
func New(options Options) *Server {
	return &Server{
		token:     options.Token,
		driver:    options.Driver,
		builder:   options.Builder,
		namespace: options.Namespace,
	}
}

// Handler returns the HTTP handler for the Runtime Control endpoint.
func (s *Server) Handler() http.Handler { return s }

// ServeHTTP authenticates and dispatches one Runtime Control request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !httpx.ValidInternalToken(r, s.token) {
		httpx.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "Invalid internal service token"})
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		httpx.WriteJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "Runtime Control accepts POST"})
		return
	}

	var request map[string]any
	if err := httpx.DecodeJSON(r, &request, httpx.JSONBodyLimit()); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, httpx.ErrBodyTooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		httpx.WriteJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	if request == nil {
		request = map[string]any{}
	}

	switch runtimeControlOperation(r.URL.Path, request) {
	case runtimeControlOpDeploy:
		s.handleDeploy(w, r, request)
	case runtimeControlOpRemove:
		s.handleRemove(w, r, request)
	case runtimeControlOpStatus:
		s.handleStatus(w, r, request)
	case runtimeControlOpLogs:
		s.handleLogs(w, r, request)
	case runtimeControlOpListPods:
		s.handleListPods(w, r, request)
	case runtimeControlOpBuild:
		s.handleBuild(w, r, request)
	case runtimeControlOpProbeBuilder:
		s.handleProbeBuilder(w, r)
	default:
		httpx.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "Unknown Runtime Control operation"})
	}
}
