package mcpconformance

import (
	"maps"
	"net/http"
	"slices"
	"strings"
)

type statelessFixtureValidation struct {
	Kind   string         `json:"kind"`
	Status int            `json:"status,omitempty"`
	Body   map[string]any `json:"body,omitempty"`
	ID     any            `json:"id,omitempty"`
	Method string         `json:"method,omitempty"`
	Params map[string]any `json:"params,omitempty"`
}

// This boundary follows the pinned upstream mock-server/stateless.ts helper.
// Wire-schema diagnostics and scenario grading are separate responsibilities.
func validateStatelessFixtureRequest(headerVersion string, id any, method string, params, capabilities map[string]any, supported []string) statelessFixtureValidation {
	reject := func(code int, message string) statelessFixtureValidation {
		return statelessFixtureValidation{Kind: "reject", Status: http.StatusBadRequest,
			Body: map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}}}
	}
	if headerVersion == "" {
		return reject(-32020, "Missing MCP-Protocol-Version header")
	}
	meta, _ := params["_meta"].(map[string]any)
	keys := []string{"io.modelcontextprotocol/protocolVersion", "io.modelcontextprotocol/clientCapabilities"}
	var missing []string
	for _, key := range keys {
		if _, exists := meta[key]; !exists {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		return reject(-32602, "Invalid params: missing _meta keys: "+strings.Join(missing, ", "))
	}
	if meta[keys[0]] != headerVersion {
		return reject(-32020, "MCP-Protocol-Version header does not match _meta.protocolVersion")
	}
	if !slices.Contains(supported, headerVersion) {
		result := reject(-32022, "Unsupported protocol version")
		result.Body["error"].(map[string]any)["data"] = map[string]any{"supported": supported, "requested": headerVersion}
		return result
	}
	if method == "server/discover" {
		result := withRequiredFixtureResultFields(method, map[string]any{"supportedVersions": supported, "capabilities": capabilities,
			"_meta": map[string]any{"io.modelcontextprotocol/serverInfo": map[string]any{"name": "conformance-mock-server", "version": "1.0.0"}}})
		return statelessFixtureValidation{Kind: "handled", Status: http.StatusOK, Body: map[string]any{"jsonrpc": "2.0", "id": id, "result": result}}
	}
	if params == nil {
		params = map[string]any{}
	}
	return statelessFixtureValidation{Kind: "route", ID: id, Method: method, Params: params}
}

func withRequiredFixtureResultFields(method string, result map[string]any) map[string]any {
	stamped := maps.Clone(result)
	if stamped == nil {
		return nil
	}
	if stamped["resultType"] == nil {
		stamped["resultType"] = "complete"
	}
	if slices.Contains([]string{"server/discover", "tools/list", "prompts/list", "resources/list", "resources/templates/list", "resources/read"}, method) {
		if stamped["ttlMs"] == nil {
			stamped["ttlMs"] = 0
		}
		if stamped["cacheScope"] == nil {
			stamped["cacheScope"] = "private"
		}
	}
	return stamped
}

func serveStatelessFixturePreamble(w http.ResponseWriter, r *http.Request, version string, id any, method string, params, capabilities map[string]any) bool {
	if version != "draft" && version < "2026-07-28" {
		return false
	}
	validation := validateStatelessFixtureRequest(r.Header.Get("Mcp-Protocol-Version"), id, method, params, capabilities, []string{version})
	if validation.Kind == "route" {
		return false
	}
	writeJSON(w, validation.Status, validation.Body)
	return true
}

func serveAuthFixturePreamble(w http.ResponseWriter, r *http.Request, version string, id any, method string, params map[string]any) bool {
	if serveStatelessFixturePreamble(w, r, version, id, method, params, map[string]any{"tools": map[string]any{}}) {
		return true
	}
	if (version == "draft" || version >= "2026-07-28") && method != "tools/list" && method != "tools/call" {
		writeJSON(w, http.StatusNotFound, map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32601, "message": "Method not found"}})
		return true
	}
	return false
}
