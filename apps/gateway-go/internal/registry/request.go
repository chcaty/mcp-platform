package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mcp-platform/gateway/internal/routetarget"
)

// RawRequestOptions describes one request sent outside the SDK shape.
type RawRequestOptions struct {
	// Method is the JSON-RPC method.
	Method string
	// Params is the JSON-RPC params object; it may be nil.
	Params any
	// ID is the JSON-RPC id echoed back by the server.
	ID any
	// PodID pins the replica. Empty uses the server's default connection.
	PodID string
	// ClientAcceptsTasks declares the tasks extension in the request's client
	// capabilities. It is what makes a downstream return a task instead of doing
	// the work inline, so it must reflect what the *caller* declared.
	ClientAcceptsTasks bool
	// ToolSchema is the discovered schema used by the HTTP transport to mirror
	// only x-mcp-header annotated arguments.
	ToolSchema map[string]any
	// ExpectedTargetID rejects a stale generated resource before forwarding it
	// to a replacement runtime. Empty retains legacy unbound request semantics.
	ExpectedTargetID string
}

type RequestTarget struct {
	PodID    string
	TargetID string
}

// RawRequest sends a JSON-RPC request to a downstream MCP server.
func (r *Registry) RawRequest(ctx context.Context, serverID, podID string, method string, params any, id any) (any, error) {
	return r.RawRequestWith(ctx, serverID, RawRequestOptions{
		Method: method, Params: params, ID: id, PodID: podID,
	})
}

// RawRequestWith sends one request with the modern-protocol framing.
//
// It mirrors `rawRequest` in the removed apps/gateway/src/registry.ts: the MCP transport
// headers (`mcp-protocol-version`, `mcp-method`, `mcp-name`, `mcp-param-*`), the
// negotiated session id, and a `_meta` envelope carrying the protocol version,
// the client info and the client capabilities. The envelope is what tells a
// downstream whether the caller understands tasks, so omitting it means a
// task-capable server never returns one.
func (r *Registry) RawRequestWith(ctx context.Context, serverID string, options RawRequestOptions) (any, error) {
	result, _, err := r.RawRequestWithTarget(ctx, serverID, options)
	return result, err
}

// RawRequestWithTarget returns the runtime selected under the same registry
// lock as the request. Resource ownership must never be inferred from a later
// snapshot or from the requested (possibly empty) replica ID.
func (r *Registry) RawRequestWithTarget(ctx context.Context, serverID string, options RawRequestOptions) (any, RequestTarget, error) {
	if r.isClosed() {
		return nil, RequestTarget{}, errRegistryClosed
	}
	podID := options.PodID

	r.mu.RLock()
	entry, ok := r.servers[serverID]
	if !ok {
		r.mu.RUnlock()
		return nil, RequestTarget{}, fmt.Errorf("unknown server: %s", serverID)
	}
	conn := entry.connectionFor(podID)
	config := entry.snapshot.Config
	if options.Method == "tools/call" && options.ToolSchema == nil {
		if params, ok := options.Params.(map[string]any); ok {
			name, _ := params["name"].(string)
			for _, tool := range entry.snapshot.Tools {
				if tool.Name == name {
					options.ToolSchema = tool.InputSchema
					break
				}
			}
		}
	}
	r.mu.RUnlock()

	if conn == nil {
		return nil, RequestTarget{}, fmt.Errorf("no connection for server %s pod %s", serverID, podID)
	}
	target := RequestTarget{PodID: conn.podID, TargetID: routetarget.ID(config.ToRouteServerEntry(), conn.podID, config.CapabilityRevision)}
	if options.ExpectedTargetID != "" && options.ExpectedTargetID != target.TargetID {
		return nil, target, fmt.Errorf("resource-producing runtime for server %s pod %s has changed", serverID, podID)
	}

	raw, err := r.requestWithRecovery(ctx, conn, config, options)
	if err != nil {
		return nil, target, err
	}
	var result any
	if len(raw) == 0 {
		return nil, target, nil
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, target, fmt.Errorf("decode downstream result: %w", err)
	}
	return result, target, nil
}

// truncatedDetail renders a bounded slice of a response body for an error.
func truncatedDetail(body []byte) string {
	text := strings.TrimSpace(string(body))
	if text == "" {
		return ""
	}
	if len(text) > 500 {
		text = text[:500]
	}
	return ": " + text
}

// RPCError is a JSON-RPC error from a downstream server.
type RPCError struct {
	Code    int
	Message string
	Data    json.RawMessage
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("JSON-RPC error %d: %s", e.Code, e.Message)
}
