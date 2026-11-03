package registry

import (
	"encoding/base64"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/mcp-platform/mcpapps"
	"github.com/mcp-platform/mcptasks"
)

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
					headers.Set("Mcp-Param-"+headerName, encodeHeaderValue(formatted))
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

// encodeHeaderValue preserves values that HTTP would reject, trim, or confuse
// with an encoded sentinel. This follows the SDK's unexported SEP-2243 helper;
// the raw proxy cannot use CallTool without discarding extension result fields.
func encodeHeaderValue(value string) string {
	encode := strings.HasPrefix(value, "=?base64?") && strings.HasSuffix(value, "?=")
	if len(value) > 0 {
		encode = encode || value[0] == ' ' || value[0] == '\t' || value[len(value)-1] == ' ' || value[len(value)-1] == '\t'
	}
	for _, char := range value {
		if char < 0x20 || char > 0x7e {
			encode = true
			break
		}
	}
	if encode {
		return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(value)) + "?="
	}
	return value
}
