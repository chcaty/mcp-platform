package registry

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/mcp-platform/gateway/internal/auth"
	"github.com/mcp-platform/mcpapps"
	"github.com/mcp-platform/mcptasks"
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
	podID := options.PodID

	r.mu.RLock()
	entry, ok := r.servers[serverID]
	if !ok {
		r.mu.RUnlock()
		return nil, fmt.Errorf("unknown server: %s", serverID)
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
		return nil, fmt.Errorf("no connection for server %s pod %s", serverID, podID)
	}

	raw, err := r.requestWithRecovery(ctx, conn, config, options)
	if err != nil {
		return nil, err
	}
	var result any
	if len(raw) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("decode downstream result: %w", err)
	}
	return result, nil
}

// frameParams installs the `_meta` envelope a modern-protocol request carries.
func frameParams(params any, protocolVersion string, clientAcceptsTasks bool) map[string]any {
	framed := map[string]any{}
	source, _ := params.(map[string]any)
	for key, value := range source {
		framed[key] = value
	}

	meta := map[string]any{}
	if existing, ok := framed["_meta"].(map[string]any); ok {
		for key, value := range existing {
			meta[key] = value
		}
	}

	capabilities := map[string]any{}
	if existing, ok := meta["io.modelcontextprotocol/clientCapabilities"].(map[string]any); ok {
		for key, value := range existing {
			capabilities[key] = value
		}
	}
	extensions := map[string]any{}
	if existing, ok := capabilities["extensions"].(map[string]any); ok {
		for key, value := range existing {
			extensions[key] = value
		}
	}
	extensions[mcpapps.ExtensionID] =
		// The App extension is declared unconditionally: the Gateway serves
		// `ui://` resources for a publication whether or not the caller asked.
		map[string]any{"mimeTypes": []string{mcpapps.ResourceMIMEType}}
	if clientAcceptsTasks {
		extensions[mcptasks.ExtensionID] = mcptasks.ServerCapability()
	} else {
		// The routing decision, not unvalidated metadata, controls task replies.
		delete(extensions, mcptasks.ExtensionID)
	}
	// A protocol version is only known after a successful handshake; before that
	// the envelope would declare a version the peer never agreed to.
	if protocolVersion != "" {
		meta["io.modelcontextprotocol/protocolVersion"] = protocolVersion
	}
	meta["io.modelcontextprotocol/clientInfo"] = map[string]any{"name": "mcp-platform", "version": "0.1.0"}
	capabilities["extensions"] = extensions
	meta["io.modelcontextprotocol/clientCapabilities"] = capabilities

	framed["_meta"] = meta
	return framed
}

// setProtocolHeaders applies the SEP-2663 headers the Node Gateway sends.
func setProtocolHeaders(req *http.Request, method string, framedParams map[string]any, protocolVersion, sessionID string, toolSchema map[string]any) {
	if protocolVersion != "" {
		req.Header.Set("Mcp-Protocol-Version", protocolVersion)
	}
	req.Header.Set("Mcp-Method", method)

	// `tools/call` addresses a tool by name; the tasks methods address a task.
	// A conformant server rejects a mismatch between the header and the body.
	if name, _ := framedParams["name"].(string); (method == "tools/call" || method == "prompts/get") && name != "" {
		req.Header.Set("Mcp-Name", name)
	}
	if uri, _ := framedParams["uri"].(string); method == "resources/read" && uri != "" {
		req.Header.Set("Mcp-Name", uri)
	}
	if taskID, _ := framedParams["taskId"].(string); strings.HasPrefix(method, "tasks/") && taskID != "" {
		req.Header.Set("Mcp-Name", taskID)
	}
	if method == "tools/call" && protocolVersion >= modernProtocolVersion {
		arguments, _ := framedParams["arguments"].(map[string]any)
		setAnnotatedParamHeaders(req.Header, toolSchema, arguments)
	}
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}
}

// setAnnotatedParamHeaders follows the same properties-only traversal as the
// official SDK's Streamable HTTP client. Raw proxy requests cannot use the
// SDK's CallTool method because task and vendor extension results must survive.
func setAnnotatedParamHeaders(headers http.Header, schema, arguments map[string]any) {
	var visit func(map[string]any, map[string]any)
	visit = func(current, values map[string]any) {
		properties, _ := current["properties"].(map[string]any)
		for key, raw := range properties {
			property, _ := raw.(map[string]any)
			value, present := values[key]
			if !present || value == nil {
				continue
			}
			if headerName, ok := property["x-mcp-header"].(string); ok && headerName != "" {
				if formatted, ok := headerPrimitive(value); ok {
					if !isASCII(formatted) {
						formatted = "=?base64?" + base64.StdEncoding.EncodeToString([]byte(formatted)) + "?="
					}
					headers.Set("Mcp-Param-"+headerName, formatted)
				}
			}
			if nested, ok := value.(map[string]any); ok {
				visit(property, nested)
			}
		}
	}
	visit(schema, arguments)
}

func headerPrimitive(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, true
	case bool:
		return strconv.FormatBool(typed), true
	case float64:
		if typed == math.Trunc(typed) && typed >= -(1<<53-1) && typed <= 1<<53-1 {
			return strconv.FormatInt(int64(typed), 10), true
		}
	case int:
		if typed >= -(1<<53-1) && typed <= 1<<53-1 {
			return strconv.Itoa(typed), true
		}
	case int64:
		if typed >= -(1<<53-1) && typed <= 1<<53-1 {
			return strconv.FormatInt(typed, 10), true
		}
	}
	return "", false
}

func isASCII(value string) bool {
	for _, char := range value {
		if char > 127 {
			return false
		}
	}
	return true
}

// jsonRPCIDsEqual reports whether a response id is the one that was sent.
//
// JSON-RPC ids are a string, a number or null, and the two sides have to agree on
// the type as well as the value: the string "1" is not the number 1. The previous
// implementation compared fmt.Sprintf("%v") renderings, so a downstream that
// echoed a differently-typed id was accepted as the answer to the request.
//
// The SDK hands back nil, string or int64 from ID.Raw() (its MakeID coerces
// numeric ids to int64); callers here pass nil, string, int or a decoded float64.
// Both sides are normalised onto JSON's three id shapes first.
func jsonRPCIDsEqual(got, want any) bool {
	gotKind, gotValue := jsonIDShape(got)
	wantKind, wantValue := jsonIDShape(want)
	return gotKind == wantKind && gotValue == wantValue
}

// jsonIDShape normalises an id onto (kind, canonical value), where kind is
// "null", "string" or "number". A value of any other type cannot be a JSON-RPC
// id, so it matches nothing.
//
// A numeric id is canonicalised into the one shape both sides can agree on: an
// integral number becomes the exact int64 decimal the SDK's MakeID derives from
// it (int64(v)), with no magnitude cutoff; a fractional number keeps the
// shortest faithful rendering.
func jsonIDShape(value any) (kind, canonical string) {
	switch typed := value.(type) {
	case nil:
		return "null", ""
	case string:
		return "string", typed
	case int:
		return "number", strconv.FormatInt(int64(typed), 10)
	case int64:
		return "number", strconv.FormatInt(typed, 10)
	case float64:
		// An integral number is the same id however the caller spelled it, and
		// both sides have to render it identically. The response side is an
		// int64: MakeID coerces every numeric id with `int64(v)`, and the request
		// itself is written from that int64. So the canonical form is the exact
		// int64 rendering. The old code used it only below an arbitrary 2^62
		// cutoff and sent everything above through 'g', which produced "5e+18"
		// for an id the SDK carried as 5000000000000000000 — the response was
		// skipped as a mismatch and the call spun until its deadline.
		//
		// `strconv.FormatFloat(typed, 'f', -1, 64)` is NOT an equivalent fix:
		// prec -1 keeps the *shortest* digits that round-trip, so 2^62 renders
		// as 4611686018427388000 while the id on the wire is exactly
		// 4611686018427387904, and it matches only for values whose shortest
		// decimal happens to be the exact integer (5e18 does, 2^62 does not).
		// See TestLargeIntegralIDComparesAcrossShapes.
		if typed == math.Trunc(typed) {
			// The range check avoids the implementation-defined float→int64
			// conversion outside int64; the bounds are exactly representable, so
			// a value equal to 2^63 is excluded rather than wrapping.
			if typed >= -(1<<63) && typed < 1<<63 {
				return "number", strconv.FormatInt(int64(typed), 10)
			}
			// Beyond int64 no response can match anyway (the SDK's coercion has
			// no int64 to derive); keep a faithful rendering rather than wrap.
			return "number", strconv.FormatFloat(typed, 'f', -1, 64)
		}
		// A fractional number has no integer form, and the SDK does not coerce
		// it. Keep the shortest rendering, so non-integral ids compare exactly
		// as they did before.
		return "number", strconv.FormatFloat(typed, 'g', -1, 64)
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return "invalid", ""
		}
		return jsonIDShape(parsed)
	}
	return "invalid", ""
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

// setDownstreamHeaders applies the MCP transport headers plus the resolved
// downstream credentials of one route.
//
// Resolution covers both the static header map (whose values may be `secret:`
// references) and the `authentication` block, which is what actually carries a
// downstream bearer token or API key. Before this existed the Gateway published
// credentials from the Manager, the Console let operators save them, and the
// data plane never sent them, so every protected MCP answered 401.
func setDownstreamHeaders(req *http.Request, config RouteConfig) error {
	headers, err := auth.DownstreamHeaders(config.ToRouteServerEntry())
	if err != nil {
		return err
	}
	setRequestHeaders(req, headers)
	return nil
}

func setRequestHeaders(req *http.Request, extra map[string]string) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range extra {
		req.Header.Set(k, v)
	}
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
