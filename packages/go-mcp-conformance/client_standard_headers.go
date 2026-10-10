package mcpconformance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
)

var standardHeaderMethods = []string{"initialize", "notifications/initialized", "tools/list", "tools/call", "resources/list", "resources/read", "prompts/list", "prompts/get"}
var standardNameMethods = []string{"tools/call", "resources/read", "prompts/get"}

// RunClientStandardHeaders ports the SEP-2243 client fixture for Mcp-Method
// and Mcp-Name. Methods the client never invokes are visible as SKIPPED.
func RunClientStandardHeaders(ctx context.Context, process ClientProcess) []Check {
	if process.Executable == "" {
		return []Check{failure("sep-2243-client-includes-standard-headers", "ClientMcpMethodHeader", "Client sends standard MCP headers", "client executable is required")}
	}
	return runClientStandardHeaders(ctx, func(ctx context.Context, url string) error {
		return runClientProcess(ctx, process, "http-standard-headers", "2026-07-28", url)
	})
}

func runClientStandardHeaders(ctx context.Context, drive func(context.Context, string) error) []Check {
	var mu sync.Mutex
	var checks []Check
	seenMethod, seenName := map[string]bool{}, map[string]bool{}
	handler := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			writer.Header().Set("Content-Type", "text/event-stream")
			_, _ = writer.Write([]byte("data: \n\n"))
			return
		}
		if request.Method == http.MethodDelete {
			writer.WriteHeader(http.StatusOK)
			return
		}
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
		mu.Lock()
		if rpc.Method != "" && !seenMethod[rpc.Method] {
			seenMethod[rpc.Method] = true
			check := newCheck("sep-2243-client-includes-standard-headers", "ClientMcpMethodHeader_"+strings.ReplaceAll(rpc.Method, "/", "_"), "Client sends correct Mcp-Method header on "+rpc.Method+" request", nil)
			check.Details = map[string]any{"expectedMethod": rpc.Method, "actualHeader": request.Header.Get("Mcp-Method")}
			if request.Header.Get("Mcp-Method") != rpc.Method {
				check.Status, check.ErrorMessage = "FAILURE", fmt.Sprintf("Mcp-Method %q does not match %q", request.Header.Get("Mcp-Method"), rpc.Method)
			}
			checks = append(checks, check)
		}
		nameField := ""
		if rpc.Method == "tools/call" || rpc.Method == "prompts/get" {
			nameField = "name"
		}
		if rpc.Method == "resources/read" {
			nameField = "uri"
		}
		if nameField != "" && !seenName[rpc.Method] {
			seenName[rpc.Method] = true
			expected, _ := rpc.Params[nameField].(string)
			check := newCheck("sep-2243-client-includes-standard-headers", "ClientMcpNameHeader_"+strings.ReplaceAll(rpc.Method, "/", "_"), "Client sends correct Mcp-Name header on "+rpc.Method+" request", nil)
			check.Details = map[string]any{"method": rpc.Method, "sourceField": "params." + nameField, "expectedValue": expected, "actualHeader": request.Header.Get("Mcp-Name")}
			if request.Header.Get("Mcp-Name") == "" || request.Header.Get("Mcp-Name") != expected {
				check.Status, check.ErrorMessage = "FAILURE", fmt.Sprintf("Mcp-Name %q does not match params.%s %q", request.Header.Get("Mcp-Name"), nameField, expected)
			}
			checks = append(checks, check)
		}
		mu.Unlock()
		if rpc.ID == nil {
			writer.WriteHeader(http.StatusAccepted)
			return
		}
		result := map[string]any{"resultType": "complete"}
		switch rpc.Method {
		case "initialize":
			result["protocolVersion"] = "2026-07-28"
			result["serverInfo"] = map[string]string{"name": "test", "version": "1"}
			result["capabilities"] = map[string]any{"tools": map[string]any{}, "resources": map[string]any{}, "prompts": map[string]any{}}
		case "server/discover":
			result["supportedVersions"] = []string{"2026-07-28"}
			result["capabilities"] = map[string]any{"tools": map[string]any{}, "resources": map[string]any{}, "prompts": map[string]any{}}
		case "tools/list":
			result["tools"] = []map[string]any{{"name": "test_headers", "description": "A simple tool used to test that HTTP headers are sent correctly", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "required": []any{}}}, {"name": "my-hyphenated-tool", "description": "Tool with hyphen in name", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "required": []any{}}}}
		case "tools/call":
			result["content"] = []map[string]string{{"type": "text", "text": "Headers test completed"}}
		case "resources/list":
			result["resources"] = []map[string]string{{"uri": "file:///path/to/file%20name.txt", "name": "File with spaces"}, {"uri": "https://example.com/resource?id=123", "name": "Resource with query string"}}
		case "resources/read":
			result["contents"] = []any{}
		case "prompts/list":
			result["prompts"] = []map[string]string{{"name": "test_prompt", "description": "A simple prompt for header testing"}}
		case "prompts/get":
			result["messages"] = []any{}
		}
		if strings.HasSuffix(rpc.Method, "/list") || rpc.Method == "resources/read" {
			result["ttlMs"] = 0
			result["cacheScope"] = "private"
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	driveErr := drive(ctx, server.URL)
	mu.Lock()
	defer mu.Unlock()
	for _, method := range standardHeaderMethods {
		if !seenMethod[method] {
			check := newCheck("sep-2243-client-includes-standard-headers", "ClientMcpMethodHeader_"+strings.ReplaceAll(method, "/", "_"), "Client sends correct Mcp-Method header on "+method+" request", nil)
			check.Status, check.ErrorMessage = "SKIPPED", "Client did not send a "+method+" request"
			checks = append(checks, check)
		}
	}
	for _, method := range standardNameMethods {
		if !seenName[method] {
			check := newCheck("sep-2243-client-includes-standard-headers", "ClientMcpNameHeader_"+strings.ReplaceAll(method, "/", "_"), "Client sends correct Mcp-Name header on "+method+" request", nil)
			check.Status, check.ErrorMessage = "SKIPPED", "Client did not send a "+method+" request"
			checks = append(checks, check)
		}
	}
	if driveErr != nil && len(checks) > 0 {
		if checks[0].Details == nil {
			checks[0].Details = map[string]any{}
		}
		checks[0].Details["processError"] = driveErr.Error()
	}
	return checks
}
