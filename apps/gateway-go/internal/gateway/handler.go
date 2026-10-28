// Package gateway implements the MCP reverse proxy handler.
package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/admission"
	"github.com/mcp-platform/gateway/internal/audit"
	"github.com/mcp-platform/gateway/internal/download"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/gateway/internal/resourcestore"
	"github.com/mcp-platform/gateway/internal/taskstore"
	"github.com/mcp-platform/gateway/internal/tasktoken"
	"github.com/mcp-platform/mcpapps"
	"github.com/mcp-platform/mcptasks"
)

const (
	platformCurrentUserToolName = "platform_get_current_user"
)

// Handler is the MCP reverse proxy that aggregates downstream servers.
type Handler struct {
	registry  *registry.Registry
	audit     *audit.Writer
	grants    func() []contracts.AccessGrant
	tasks     TaskOptions
	learned   resourcestore.Store
	downloads *download.Proxy
	// publicBaseURL is the Gateway's externally reachable origin, used to build
	// signed download links. Empty falls back to the request's own host.
	publicBaseURL string
	// admission is nil when backpressure control is off; every call is then
	// admitted, which is the default configuration.
	admission       AdmissionPort
	taskHandler     TaskHandler
	publication     *publicationRoute
	observeToolCall func(serverID, tool, status string, duration time.Duration)
}

// TaskOptions wires the platform-owned Tasks V2 flow.
type TaskOptions struct {
	// OnChange coalesces a background load refresh after a successful task write.
	OnChange func()
	// Tokens issues the caller-facing, owner-bound task id.
	Tokens *tasktoken.Codec
	// Store persists the task so another replica can resolve a follow-up poll.
	Store taskstore.Store
	// TTL bounds a record when the downstream declares no task lifetime.
	TTL time.Duration
	// SelectPod picks a replica for one call and reserves a slot on it. The
	// caller must ReleasePod when the call finishes.
	SelectPod func(serverID string) string
	// ReleasePod returns a reserved slot.
	ReleasePod func(serverID, podID string)
	// AcquireListen limits long-lived task streams across routing generations.
	AcquireListen func() (release func(), ok bool)
	// OnListenRead counts task status reads made by subscriptions.
	OnListenRead func(failed bool)
	// ListenStop ends streams before HTTP shutdown drains active requests.
	ListenStop <-chan struct{}
	// PolicyStop ends streams when their pinned authorization view is replaced.
	PolicyStop <-chan struct{}
	// SpreadStatelessCalls distributes non-task calls across the replicas of a
	// multi-replica server instead of always using the first connection.
	SpreadStatelessCalls bool
}

const (
	// admissionOverloadedErrorCode is the JSON-RPC code a saturation rejection
	// uses. It matches OVERLOADED_ERROR_CODE in the removed apps/gateway/src/admission.ts and
	// is deliberately distinct from the MCP protocol codes: a caller must be able
	// to tell "the platform is busy" from "your request was wrong".
	admissionOverloadedErrorCode = -32000
	// admissionInternalErrorCode reports that the admission decision itself
	// failed, which is a platform fault rather than a saturated replica.
	admissionInternalErrorCode = -32603
)

// enabled reports whether task ids can be issued at all.
func (o TaskOptions) enabled() bool {
	return o.Tokens != nil && o.Tokens.Enabled()
}

// Option configures a Handler.
type Option func(*Handler)

// WithTasks enables the platform-owned Tasks V2 flow.
func WithTasks(options TaskOptions) Option {
	return func(h *Handler) { h.tasks = options }
}

// AdmissionPort decides whether one call may proceed.
//
// It is an interface rather than the concrete controller so the handler stays
// testable and so a caller can supply any policy. Admit answers with a release
// the handler must run once the call has been recorded on its replica.
type AdmissionPort interface {
	Admit(ctx context.Context, serverID string, kind admission.Kind) (*admission.Verdict, error)
}

// WithAdmission wires backpressure control. Without it every call is admitted,
// which is what GATEWAY_ADMISSION_MODE=off (the default) wants.
func WithAdmission(port AdmissionPort) Option {
	return func(h *Handler) { h.admission = port }
}

// WithLearnedResources wires the dynamic-resource ownership store. Without it a
// `resources/read` can only resolve URIs that appear in `resources/list`.
func WithLearnedResources(learned resourcestore.Store) Option {
	return func(h *Handler) { h.learned = learned }
}

// WithDownloadProxy enables signed download links for same-origin file links
// found in tool results.
func WithDownloadProxy(proxy *download.Proxy) Option {
	return func(h *Handler) { h.downloads = proxy }
}

// WithPublicBaseURL sets the origin used for signed download links.
func WithPublicBaseURL(baseURL string) Option {
	return func(h *Handler) { h.publicBaseURL = strings.TrimRight(baseURL, "/") }
}

// WithToolCallObserver records tool calls without affecting request handling.
func WithToolCallObserver(observe func(serverID, tool, status string, duration time.Duration)) Option {
	return func(h *Handler) { h.observeToolCall = observe }
}

// New creates a gateway handler.
func New(reg *registry.Registry, auditWriter *audit.Writer, grantsFn func() []contracts.AccessGrant, options ...Option) *Handler {
	handler := &Handler{
		registry: reg,
		audit:    auditWriter,
		grants:   grantsFn,
	}
	for _, apply := range options {
		apply(handler)
	}
	if handler.learned == nil {
		handler.learned = resourcestore.NewMemory()
	}
	return handler
}

// ServeMCP handles an MCP JSON-RPC request.
func (h *Handler) serveBusinessMCP(w http.ResponseWriter, r *http.Request, user *contracts.UserContext, requestID string, serverID string) {
	started := time.Now()

	// Read and parse the JSON-RPC request.
	var rpcReq jsonRPCRequest
	if err := json.NewDecoder(r.Body).Decode(&rpcReq); err != nil {
		h.writeError(w, -32700, "Parse error", rpcReq.ID)
		return
	}
	params, _ := rpcReq.Params.(map[string]any)
	platformCall := rpcReq.Method == "tools/call" && params["name"] == platformCurrentUserToolName
	if !platformCall {
		if problem := h.publicationProblem(user); problem != "" {
			h.writeError(w, -32602, problem, rpcReq.ID)
			h.auditWrite(requestID, user, rpcReq.Method, h.publication.id, false, time.Since(started), problem)
			return
		}
	}

	switch rpcReq.Method {
	case "initialize":
		h.handleInitialize(w, &rpcReq, user, requestID, serverID, started)
	case "ping":
		h.handlePing(w, &rpcReq, user, requestID, serverID, started)
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/list":
		h.handleToolsList(w, &rpcReq, user, requestID, serverID, started)
	case "tools/call":
		h.handleToolsCall(w, r, &rpcReq, user, requestID, serverID, started)
	case mcptasks.MethodListV1:
		h.handleTasksListV1(w, r, &rpcReq, user, requestID, serverID)
	case "resources/list":
		h.handleResourcesList(w, &rpcReq, user, requestID, serverID, started)
	case "resources/templates/list":
		h.handleResourceTemplatesList(w, &rpcReq, user, requestID, serverID, started)
	case "resources/read":
		h.handleResourcesRead(w, r, &rpcReq, user, requestID, serverID, started)
	case "prompts/list":
		h.handlePromptsList(w, &rpcReq, user, requestID, serverID, started)
	case "prompts/get":
		h.handlePromptsGet(w, r, &rpcReq, user, requestID, serverID, started)
	default:
		h.writeError(w, -32601, fmt.Sprintf("Method not found: %s", rpcReq.Method), rpcReq.ID)
	}
}

func (h *Handler) handleInitialize(w http.ResponseWriter, req *jsonRPCRequest, user *contracts.UserContext, requestID, serverID string, started time.Time) {
	capabilities := map[string]any{
		"tools":     map[string]any{},
		"resources": map[string]any{},
		"prompts":   map[string]any{},
	}
	if h.hasAppTools(user, serverID) {
		capabilities["extensions"] = map[string]any{mcpapps.ExtensionID: mcpapps.ServerCapability()}
	}
	// The tasks extension is only declared when it can actually be honoured: a
	// caller that sees the declaration will send the client capability and expect
	// a task id back.
	if h.tasks.enabled() && h.anyServerSupportsTasks(user, serverID) {
		extensions, _ := capabilities["extensions"].(map[string]any)
		if extensions == nil {
			extensions = map[string]any{}
			capabilities["extensions"] = extensions
		}
		extensions[mcptasks.ExtensionID] = mcptasks.ServerCapability()
	}
	result := map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    capabilities,
		"serverInfo": map[string]string{
			"name":    "mcp-platform-gateway",
			"version": "0.1.0-go",
		},
	}
	h.writeResult(w, req.ID, result)
}

// handlePing answers the base-protocol `ping` utility method.
//
// The Node Gateway never had to implement it: the MCP SDK's server does. Go
// answered -32601, which broke every liveness probe that goes through the
// Gateway — including the Manager's own `POST /api/servers/:id/check`, whose
// report then always claimed the service was unreachable.
func (h *Handler) handlePing(w http.ResponseWriter, rpcReq *jsonRPCRequest, user *contracts.UserContext, requestID, serverID string, started time.Time) {
	h.writeResult(w, rpcReq.ID, map[string]any{})
	h.auditWrite(requestID, user, "platform.ping", serverID, true, time.Since(started), "")
}
