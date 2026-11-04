package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/mcpmeta"
	"github.com/mcp-platform/mcpapps"
	"github.com/mcp-platform/mcptasks"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxMCPBody = 10 << 20

// TaskHandler is a platform policy port, not a transport implementation.
type TaskHandler func(context.Context, []byte, *contracts.UserContext, string) []byte

// WithTaskHandler registers the handler that answers the tasks/* methods
// before the SDK's own dispatch sees them.
func WithTaskHandler(handler TaskHandler) Option {
	return func(h *Handler) { h.taskHandler = handler }
}

// rawResult avoids decoding extension content into SDK-specific result types.
type rawResult struct {
	mcp.ResultBase
	raw json.RawMessage
}

func (r *rawResult) MarshalJSON() ([]byte, error) { return r.raw, nil }

// ServeMCP uses a stateless SDK server. Authorization is evaluated per request,
// so a cached session cannot retain grants revoked by a later snapshot.
func (h *Handler) ServeMCP(w http.ResponseWriter, r *http.Request, user *contracts.UserContext, requestID, serverID string) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMCPBody))
	if err != nil {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	message, err := jsonrpc.DecodeMessage(body)
	if err != nil {
		h.writeError(w, -32700, "Parse error", nil)
		return
	}
	request, ok := message.(*jsonrpc.Request)
	if !ok {
		h.writeError(w, -32600, "Expected MCP request", nil)
		return
	}
	if request.Method == "initialize" && len(request.Params) == 0 && r.Header.Get("Mcp-Protocol-Version") < "2026-07-28" {
		request.Params = json.RawMessage(`{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"legacy-platform-client","version":"unknown"}}`)
		body, err = jsonrpc.EncodeMessage(request)
		if err != nil {
			h.writeError(w, -32600, "Invalid request", request.ID.Raw())
			return
		}
	}
	if h.serveTaskListen(w, r, user, requestID, serverID, request) {
		return
	}
	if changed, err := ignoreLegacyTaskHint(request, r.Header.Get("Mcp-Protocol-Version")); err != nil {
		h.writeError(w, -32600, "Invalid request", request.ID.Raw())
		return
	} else if changed {
		body, err = jsonrpc.EncodeMessage(request)
		if err != nil {
			h.writeError(w, -32600, "Invalid request", request.ID.Raw())
			return
		}
	}
	if problem := taskNameHeaderProblem(r, request); problem != "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		h.writeError(w, mcp.CodeHeaderMismatch, problem, request.ID.Raw())
		return
	}
	r = r.Clone(r.Context())
	r.Body = io.NopCloser(bytes.NewReader(body))
	// Legacy callers omitted transport headers before the SDK migration.
	// Only fill missing legacy headers; never override explicit modern headers.
	if r.Header.Get("Content-Type") == "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if r.Header.Get("Accept") == "" && r.Header.Get("Mcp-Protocol-Version") < "2026-07-28" {
		r.Header.Set("Accept", "application/json, text/event-stream")
	}
	capabilities := &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}, Resources: &mcp.ResourceCapabilities{}, Prompts: &mcp.PromptCapabilities{}}
	if h.hasAppTools(user, serverID) {
		capabilities.Extensions = map[string]any{mcpapps.ExtensionID: mcpapps.ServerCapability()}
	}
	if h.tasks.enabled() && h.anyServerSupportsTasks(user, serverID) {
		if capabilities.Extensions == nil {
			capabilities.Extensions = map[string]any{}
		}
		capabilities.Extensions[mcptasks.ExtensionID] = mcptasks.ServerCapability()
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "mcp-platform-gateway", Version: "0.1.0-go"}, &mcp.ServerOptions{
		Capabilities: capabilities,
		SetCacheable: func(_ context.Context, _ mcp.Request, c *mcp.Cacheable) {
			c.TTLMs, c.CacheScope = 0, "private"
		},
	})
	if r.Header.Get("Mcp-Protocol-Version") >= mcptasks.SpecVersion {
		if err := h.registerSDKToolSchema(server, request, user, serverID); err != nil {
			h.writeError(w, -32603, err.Error(), request.ID.Raw())
			return
		}
	}
	// Custom methods use the same SDK validation/middleware path. The original
	// body remains the source of truth for unknown params and _meta fields.
	_ = mcp.AddReceivingCustomMethod(server, request.Method, func(context.Context, *mcp.ServerSession, *mcp.ParamsBase) (*rawResult, error) {
		return nil, fmt.Errorf("unhandled custom method")
	}) // Standard method names are already registered by the SDK.
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			// Legacy SDK sessions intentionally detach HTTP disconnects. Platform
			// calls must still obey their original HTTP request's cancellation.
			ctx, cancel := context.WithCancel(ctx)
			stop := context.AfterFunc(r.Context(), cancel)
			defer func() { stop(); cancel() }()
			if method == "initialize" {
				result, err := next(ctx, method, req)
				if err != nil {
					return nil, err
				}
				data, err := json.Marshal(result)
				if err != nil {
					return nil, err
				}
				var initialized map[string]any
				if err := json.Unmarshal(data, &initialized); err != nil {
					return nil, err
				}
				caps, _ := initialized["capabilities"].(map[string]any)
				if initialized["protocolVersion"] != mcptasks.SpecVersion {
					if extensions, ok := caps["extensions"].(map[string]any); ok {
						delete(extensions, mcptasks.ExtensionID)
					}
				}
				if initialized["protocolVersion"] == mcptasks.ProtocolVersionV1 && h.tasks.enabled() {
					if legacy := h.legacyTaskCapabilities(user, serverID); legacy != nil {
						caps["tasks"] = legacy
					}
				}
				data, err = json.Marshal(initialized)
				return &rawResult{raw: data}, err
			}
			if method == "server/discover" || method == "notifications/initialized" || method == "notifications/cancelled" {
				return next(ctx, method, req)
			}
			if strings.HasPrefix(method, "notifications/") {
				return nil, nil
			}
			call := r.Clone(ctx)
			ctx = mcpmeta.WithProtocolVersion(ctx, r.Header.Get("Mcp-Protocol-Version"))
			call = call.WithContext(ctx)
			call.Body = io.NopCloser(bytes.NewReader(body))
			response := &rpcResponseWriter{header: make(http.Header)}
			if h.taskHandler != nil {
				if err := h.taskRequestPolicy(request.Method, request.Params, r.Header.Get("Mcp-Protocol-Version")); err != nil {
					return nil, err
				}
				if problem := h.taskRequestScope(request.Method, request.Params, user, serverID); problem != "" {
					return nil, &jsonrpc.Error{Code: -32602, Message: problem}
				}
				if task := h.taskHandler(ctx, body, user, requestID); task != nil {
					h.rememberTaskLinkedResources(ctx, user, serverID, request, task)
					return decodeSDKResult(task, r.Header.Get("Mcp-Protocol-Version"), method)
				}
			}
			h.serveBusinessMCP(response, call, user, requestID, serverID)
			return decodeSDKResult(response.body.Bytes(), r.Header.Get("Mcp-Protocol-Version"), method)
		}
	})
	mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true, PropagateRequestCancellation: true,
	}).ServeHTTP(w, r)
}

// Task policy runs before business dispatch, so it must enforce the same
// endpoint scope as tools/call before delegating to the Node policy port.
func (h *Handler) taskRequestScope(method string, params json.RawMessage, user *contracts.UserContext, serverID string) string {
	if method != mcptasks.MethodGet && method != mcptasks.MethodUpdate && method != mcptasks.MethodCancel && method != mcptasks.MethodResultV1 {
		return ""
	}
	if problem := h.publicationProblem(user); problem != "" {
		return problem
	}
	if !h.tasks.enabled() || h.publication == nil && serverID == "" {
		return "" // The policy port validates the token and grants.
	}
	var request struct {
		TaskID string `json:"taskId"`
	}
	if err := json.Unmarshal(params, &request); err != nil {
		return "Invalid task ID"
	}
	route, err := h.tasks.Tokens.Decode(request.TaskID, user)
	if err != nil {
		return err.Error()
	}
	if h.publication != nil {
		if route.AuthorizationID != h.publicationGrant() {
			return "Task does not belong to this publication"
		}
		for _, binding := range h.publication.document.Tools {
			if binding.SourceServerID == route.SourceServerID {
				return ""
			}
		}
		return "Task source is not part of this publication"
	}
	if route.SourceServerID != serverID || route.AuthorizationID != serverID {
		return "Task does not belong to this server endpoint"
	}
	return ""
}

func (h *Handler) hasAppTools(user *contracts.UserContext, serverID string) bool {
	if h.publication != nil {
		for _, binding := range h.publication.document.Tools {
			descriptor, _ := binding.Descriptor.(map[string]any)
			meta, _ := descriptor["_meta"].(map[string]any)
			if mcpapps.InspectToolMeta(meta).Declared {
				return true
			}
		}
		return false
	}
	for _, server := range h.visibleServers(user, serverID) {
		for _, tool := range server.Tools {
			if mcpapps.InspectToolMeta(tool.Meta).Declared {
				return true
			}
		}
	}
	return false
}

func decodeSDKResult(body []byte, protocolVersion, method string) (mcp.Result, error) {
	var response struct {
		Result json.RawMessage `json:"result"`
		Error  *jsonrpc.Error  `json:"error"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("platform dispatch response: %w", err)
	}
	if response.Error != nil {
		return nil, response.Error
	}
	if len(response.Result) == 0 {
		return nil, fmt.Errorf("platform dispatch returned no result")
	}
	// The platform's raw proxy result does not implement the SDK's internal
	// complete-result interface. Preserve extension result types, but supply the
	// required discriminator when a legacy downstream result is served to a
	// 2026-07-28 client.
	if protocolVersion >= mcptasks.SpecVersion {
		var result map[string]json.RawMessage
		if err := json.Unmarshal(response.Result, &result); err != nil || result == nil {
			return nil, fmt.Errorf("platform dispatch returned an invalid result object")
		}
		if _, present := result["resultType"]; !present {
			result["resultType"] = json.RawMessage(`"complete"`)
		}
		// Gateway catalogs and resource reads depend on the current identity
		// and authorization snapshot. Do not let intermediaries cache another
		// user's view, or retain it across revocation. Raw results bypass the
		// SDK's typed Cacheable normalization, so materialize its wire fields.
		if string(result["resultType"]) == `"complete"` {
			switch method {
			case "tools/list", "resources/list", "resources/templates/list", "prompts/list", "resources/read":
				result["ttlMs"] = json.RawMessage(`0`)
				result["cacheScope"] = json.RawMessage(`"private"`)
			}
		}
		var err error
		response.Result, err = json.Marshal(result)
		if err != nil {
			return nil, err
		}
	}
	return &rawResult{raw: response.Result}, nil
}

// rpcResponseWriter adapts existing platform handlers while transport framing
// and network writes belong exclusively to the SDK.
type rpcResponseWriter struct {
	header http.Header
	body   bytes.Buffer
}

func (w *rpcResponseWriter) Header() http.Header            { return w.header }
func (*rpcResponseWriter) WriteHeader(int)                  {}
func (w *rpcResponseWriter) Write(body []byte) (int, error) { return w.body.Write(body) }
