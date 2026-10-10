package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
)

var invalidToolConstraints = []struct {
	name, id   string
	properties map[string]any
}{
	{"invalid_empty_header", "sep-2243-x-mcp-header-not-empty", map[string]any{"value": map[string]any{"type": "string", "x-mcp-header": ""}}},
	{"invalid_object_header", "sep-2243-x-mcp-header-primitive-only", map[string]any{"data": map[string]any{"type": "object", "x-mcp-header": "Data"}}},
	{"invalid_array_header", "sep-2243-x-mcp-header-primitive-only", map[string]any{"items": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "x-mcp-header": "Items"}}},
	{"invalid_null_header", "sep-2243-x-mcp-header-primitive-only", map[string]any{"nil": map[string]any{"type": "null", "x-mcp-header": "Nil"}}},
	{"invalid_number_header", "sep-2243-x-mcp-header-primitive-only", map[string]any{"score": map[string]any{"type": "number", "x-mcp-header": "Score"}}},
	{"invalid_duplicate_same_case", "sep-2243-x-mcp-header-unique", map[string]any{"field1": map[string]any{"type": "string", "x-mcp-header": "Region"}, "field2": map[string]any{"type": "string", "x-mcp-header": "Region"}}},
	{"invalid_duplicate_diff_case", "sep-2243-x-mcp-header-unique", map[string]any{"field1": map[string]any{"type": "string", "x-mcp-header": "MyField"}, "field2": map[string]any{"type": "string", "x-mcp-header": "myfield"}}},
	{"invalid_space_in_name", "sep-2243-x-mcp-header-charset", map[string]any{"value": map[string]any{"type": "string", "x-mcp-header": "My Region"}}},
	{"invalid_colon_in_name", "sep-2243-x-mcp-header-charset", map[string]any{"value": map[string]any{"type": "string", "x-mcp-header": "Region:Primary"}}},
	{"invalid_non_ascii_name", "sep-2243-x-mcp-header-charset", map[string]any{"value": map[string]any{"type": "string", "x-mcp-header": "Région"}}},
	{"invalid_control_char_name", "sep-2243-x-mcp-header-charset", map[string]any{"value": map[string]any{"type": "string", "x-mcp-header": "Region\t1"}}},
}

// RunClientInvalidToolHeaders ports the SEP-2243 invalid x-mcp-header fixture.
func RunClientInvalidToolHeaders(ctx context.Context, process ClientProcess) []Check {
	if process.Executable == "" {
		return []Check{failure("sep-2243-client-reject-invalid-tool", "ClientKeepsValidTool", "Client keeps valid tools and rejects invalid header annotations", "client executable is required")}
	}
	return runClientInvalidToolHeaders(ctx, func(ctx context.Context, url string) error {
		return runClientProcess(ctx, process, "http-invalid-tool-headers", "2026-07-28", url)
	})
}

func runClientInvalidToolHeaders(ctx context.Context, drive func(context.Context, string) error) []Check {
	var mu sync.Mutex
	listed := false
	called := map[string]bool{}
	handler := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost {
			writer.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		defer request.Body.Close()
		var rpc struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.NewDecoder(request.Body).Decode(&rpc) != nil {
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		if rpc.ID == nil {
			writer.WriteHeader(http.StatusAccepted)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		result := map[string]any{"resultType": "complete"}
		switch rpc.Method {
		case "server/discover":
			result["supportedVersions"] = []string{"2026-07-28"}
			result["capabilities"] = map[string]any{"tools": map[string]any{}}
		case "tools/list":
			mu.Lock()
			listed = true
			mu.Unlock()
			tools := []map[string]any{{"name": "valid_tool", "description": "A valid tool with correct x-mcp-header", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"region": map[string]any{"type": "string", "x-mcp-header": "Region"}}, "required": []string{"region"}}}}
			for _, item := range invalidToolConstraints {
				tools = append(tools, map[string]any{"name": item.name, "description": "Invalid x-mcp-header fixture", "inputSchema": map[string]any{"type": "object", "properties": item.properties}})
			}
			result["tools"] = tools
			result["ttlMs"] = 0
			result["cacheScope"] = "private"
		case "tools/call":
			if name, ok := rpc.Params["name"].(string); ok {
				mu.Lock()
				called[name] = true
				mu.Unlock()
			}
			result["content"] = []map[string]string{{"type": "text", "text": "Tool call received"}}
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	driveErr := drive(ctx, server.URL)
	mu.Lock()
	defer mu.Unlock()
	checks := make([]Check, 0, len(invalidToolConstraints)+2)
	if !listed {
		check := newCheck("sep-2243-invalid-tool-tools-list-gate", "ClientInvalidToolHeadersToolsList", "Client requests tools/list", nil)
		check.Status, check.ErrorMessage = "FAILURE", "Client did not send tools/list"
		checks = append(checks, check)
	}
	valid := newCheck("sep-2243-client-reject-invalid-tool", "ClientKeepsValidTool", "Client keeps valid tools while excluding invalid ones", nil)
	if !called["valid_tool"] {
		valid.Status, valid.ErrorMessage = "FAILURE", "Client did not call valid_tool"
	}
	if driveErr != nil {
		valid.Details = map[string]any{"processError": driveErr.Error()}
	}
	checks = append(checks, valid)
	for _, item := range invalidToolConstraints {
		check := newCheck(item.id, "ClientRejectsInvalidTool_"+item.name, "Client MUST NOT call tool with invalid x-mcp-header", nil)
		if called[item.name] {
			check.Status, check.ErrorMessage = "FAILURE", "Client called invalid tool "+item.name
		}
		checks = append(checks, check)
	}
	return checks
}
