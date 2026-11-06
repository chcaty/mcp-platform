// Package managementmcp exposes scoped Manager operations over the official
// MCP Streamable HTTP transport. It does not grant access to the Console.
package managementmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/mcp-platform/manager/internal/authorization"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxRequestBody = 1 << 20

// Authenticator must read the latest credential state on every call. A nil
// grant means invalid, disabled or expired; an error means the store failed.
type Authenticator interface {
	Authenticate(context.Context, string) (*authorization.Grant, error)
}

// Executor resolves entity identities and applies the grant's exact MCP scope
// before reading or changing business state. In particular, a caller-supplied
// mcpId must match the MCP owned by a repository, build or deployment. Returned
// values must contain only information visible to this grant.
type Executor interface {
	Execute(context.Context, string, json.RawMessage, *authorization.Grant) (any, error)
}

// Options defaults to a disabled endpoint and disabled writes. Both gates must
// be explicitly enabled before a deploy or publish tool can execute.
type Options struct {
	Enabled       bool
	WriteEnabled  bool
	Authorization Authenticator
	Executor      Executor
}

type handler struct {
	options Options
	mcp     http.Handler
}

type requestGrantKey struct{}

// New returns an HTTP handler suitable for /mcp/management on the Manager port.
// Every HTTP request needs a Bearer code; cookies and MCP session identifiers
// never carry authorization. Tool execution checks the current code again.
func New(options Options) http.Handler {
	h := &handler{options: options}
	if options.Enabled {
		// The tool definitions are shared. The SDK creates and closes a
		// stateless session for each request using its own HTTP context.
		server := h.server()
		h.mcp = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
			Stateless: true, JSONResponse: true, PropagateRequestCancellation: true,
		})
	}
	return h
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.options.Enabled {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	code, ok := bearerCode(r.Header)
	if !ok {
		unauthorized(w)
		return
	}
	if h.options.Authorization == nil || h.options.Executor == nil {
		http.Error(w, "management service unavailable", http.StatusServiceUnavailable)
		return
	}
	grant, err := h.authenticate(r.Context(), code)
	if err != nil {
		http.Error(w, "authorization service unavailable", http.StatusServiceUnavailable)
		return
	}
	if grant == nil {
		unauthorized(w)
		return
	}
	// Reject long-lived GET streams after authentication. A stateless endpoint
	// has no session whose identity could outlive code revocation.
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err != nil {
		http.Error(w, "request body too large or unreadable", http.StatusRequestEntityTooLarge)
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), requestGrantKey{}, grant))
	r.Body = io.NopCloser(bytes.NewReader(body))
	h.mcp.ServeHTTP(w, r)
}

func bearerCode(header http.Header) (string, bool) {
	values := header.Values("Authorization")
	if len(values) != 1 {
		return "", false
	}
	fields := strings.Fields(values[0])
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") || strings.ContainsAny(fields[1], ",;") {
		return "", false
	}
	return fields[1], true
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="management-mcp"`)
	http.Error(w, "a valid authorization code is required", http.StatusUnauthorized)
}

func (h *handler) authenticate(ctx context.Context, code string) (*authorization.Grant, error) {
	grant, err := h.options.Authorization.Authenticate(ctx, code)
	if err != nil || grant == nil {
		return nil, err
	}
	// Fail closed even when an injected authenticator accidentally returns a
	// stale record. The persistent service performs the same checks.
	if !grant.ActiveAt(time.Now()) {
		return nil, nil
	}
	return grant, nil
}

func (h *handler) server() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "mcp-platform-manager", Version: "1"}, &mcp.ServerOptions{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	for name, spec := range tools {
		// Hidden write tools remain registered so a caller that guesses their
		// names receives the same explicit execution guard as a listed tool.
		mcp.AddTool(server, &mcp.Tool{
			Name: name, Description: spec.description, InputSchema: spec.input,
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: spec.Permission == ""},
		}, func(ctx context.Context, request *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, any, error) {
			if request.Extra == nil {
				return toolError("authorization code is required")
			}
			code, ok := bearerCode(request.Extra.Header)
			if !ok {
				return toolError("authorization code is required")
			}
			current, err := h.authenticate(ctx, code)
			if err != nil {
				return toolError("authorization service unavailable")
			}
			if current == nil {
				return toolError("authorization code is no longer valid")
			}
			if !h.allows(current, spec.Permission) {
				return toolError("operation is not permitted by the authorization code or server settings")
			}
			args := request.Params.Arguments
			if len(args) == 0 {
				args = json.RawMessage(`{}`)
			}
			output, err := h.options.Executor.Execute(ctx, name, args, current)
			if err != nil {
				return toolError("management operation failed or is outside the authorized MCP scope")
			}
			// Validate serialization here so SDK protocol errors cannot reveal an
			// executor's custom marshaler error or internal credential details.
			encoded, err := json.Marshal(output)
			if err != nil {
				return toolError("management operation returned an invalid result")
			}
			return nil, json.RawMessage(encoded), nil
		})
	}
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, request)
			if err != nil || method != "tools/list" {
				return result, err
			}
			list, ok := result.(*mcp.ListToolsResult)
			if !ok {
				return result, nil
			}
			visible := make([]*mcp.Tool, 0, len(list.Tools))
			grant, _ := ctx.Value(requestGrantKey{}).(*authorization.Grant)
			for _, tool := range list.Tools {
				if spec, known := LookupTool(tool.Name); known && h.allows(grant, spec.Permission) {
					visible = append(visible, tool)
				}
			}
			list.Tools = visible
			return list, nil
		}
	})
	return server
}

func (h *handler) allows(grant *authorization.Grant, permission string) bool {
	return grant != nil && (permission == "" || h.options.WriteEnabled && grant.AllowsPermission(permission))
}

func toolError(message string) (*mcp.CallToolResult, any, error) {
	return &mcp.CallToolResult{IsError: true}, map[string]string{"error": message}, nil
}
