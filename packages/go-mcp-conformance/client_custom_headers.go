package mcpconformance

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
)

var customHeaderCases = []struct {
	property string
	header   string
	kind     string
}{
	{"region", "Region", "string"},
	{"priority", "Priority", "integer"},
	{"verbose", "Verbose", "boolean"},
	{"debug", "Debug", "boolean"},
	{"empty_val", "EmptyVal", "string"},
	{"method_val", "Method", "string"},
	{"non_ascii_val", "NonAscii", "string"},
	{"whitespace_val", "Whitespace", "string"},
	{"leading_space_val", "LeadingSpace", "string"},
	{"trailing_space_val", "TrailingSpace", "string"},
	{"internal_space_val", "InternalSpace", "string"},
	{"control_char_val", "ControlChar", "string"},
	{"crlf_val", "CrLf", "string"},
	{"tab_val", "Tab", "string"},
}

var customHeaderCheckIDs = []string{
	"sep-2243-client-supports-custom-headers",
	"sep-2243-client-mirrors-designated-params",
	"sep-2243-client-encode-values",
	"sep-2243-client-base64-unsafe",
	"sep-2243-client-omit-null",
}

var customHeaderArguments = map[string]any{
	"region": "us-west1", "priority": 42, "verbose": false,
	"debug": true, "empty_val": "", "method_val": "test-method",
	"float_val": 3.14159, "non_ascii_val": "Hello, 世界",
	"whitespace_val": " padded ", "leading_space_val": " us-west1",
	"trailing_space_val": "us-west1 ", "internal_space_val": "us west 1",
	"control_char_val": "line1\nline2", "crlf_val": "line1\r\nline2",
	"tab_val": "\tindented", "query": "SELECT * FROM users",
}

// RunClientCustomHeaders ports the official SEP-2243 fixture and 18 checks.
func RunClientCustomHeaders(ctx context.Context, process ClientProcess) []Check {
	if process.Executable == "" {
		return []Check{failure("sep-2243-client-supports-custom-headers", "ClientSupportsCustomHeaders", "Client mirrors annotated tool arguments", "client executable is required")}
	}
	fixtureContext, _ := json.Marshal(map[string]any{"toolCalls": []map[string]any{
		{"name": "test_custom_headers", "arguments": customHeaderArguments},
		{"name": "test_custom_headers_null", "arguments": map[string]any{"region": "us-east1", "priority": 1, "verbose": nil, "query": "SELECT 1"}},
	}})
	process.Environment = append(append([]string{}, process.Environment...), "MCP_CONFORMANCE_CONTEXT="+string(fixtureContext))
	return runClientCustomHeaders(ctx, func(ctx context.Context, url string) error {
		return runClientProcess(ctx, process, "http-custom-headers", "2026-07-28", url)
	})
}

func runClientCustomHeaders(ctx context.Context, drive func(context.Context, string) error) []Check {
	var mu sync.Mutex
	var checks []Check
	called, nullCalled := false, false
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
		result := map[string]any{"resultType": "complete"}
		switch rpc.Method {
		case "server/discover":
			result["supportedVersions"] = []string{"2026-07-28"}
			result["capabilities"] = map[string]any{"tools": map[string]any{}}
		case "tools/list":
			result["tools"] = customHeaderTools()
			result["ttlMs"], result["cacheScope"] = 300000, "private"
		case "tools/call":
			name, _ := rpc.Params["name"].(string)
			args, _ := rpc.Params["arguments"].(map[string]any)
			mu.Lock()
			if name == "test_custom_headers" {
				called = true
				checks = append(checks, checkCustomHeaderCall(request.Header, args)...)
			} else if name == "test_custom_headers_null" {
				nullCalled = true
				check := newCheck("sep-2243-client-omit-null", "ClientCustomHeaderOmitNull", "Client omits Mcp-Param-Verbose when argument is null or absent", nil)
				if values, present := request.Header[http.CanonicalHeaderKey("Mcp-Param-Verbose")]; present {
					check.Status, check.ErrorMessage = "FAILURE", fmt.Sprintf("unexpected Mcp-Param-Verbose: %q", values)
				}
				checks = append(checks, check)
			}
			mu.Unlock()
			result["content"] = []map[string]string{{"type": "text", "text": "Custom headers test completed"}}
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	driveErr := drive(ctx, server.URL)
	mu.Lock()
	defer mu.Unlock()
	for _, id := range customHeaderCheckIDs {
		found := false
		for _, check := range checks {
			if check.ID == id {
				found = true
				break
			}
		}
		if !found {
			check := newCheck(id, "NotObserved", "Declared custom header check was not observed", nil)
			check.Status = "FAILURE"
			if id == "sep-2243-client-omit-null" && !nullCalled {
				check.ErrorMessage = "Client did not call test_custom_headers_null"
			} else if !called {
				check.ErrorMessage = "Client did not call test_custom_headers"
			} else {
				check.ErrorMessage = "No tool call exercised this check"
			}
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

func customHeaderTools() []map[string]any {
	properties := map[string]any{}
	for _, item := range customHeaderCases {
		properties[item.property] = map[string]any{"type": item.kind, "x-mcp-header": item.header}
	}
	properties["float_val"] = map[string]any{"type": "number"}
	properties["query"] = map[string]any{"type": "string"}
	return []map[string]any{
		{"name": "test_custom_headers", "description": "Tool with x-mcp-header annotations", "inputSchema": map[string]any{"type": "object", "properties": properties, "required": []string{"region", "priority", "query"}}},
		{"name": "test_custom_headers_null", "description": "Tool testing null parameter omission", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"region": properties["region"], "priority": properties["priority"], "verbose": properties["verbose"], "query": properties["query"]}, "required": []string{"region", "priority", "query"}}},
	}
}

func checkCustomHeaderCall(headers http.Header, args map[string]any) []Check {
	var checks []Check
	support := newCheck("sep-2243-client-supports-custom-headers", "ClientSupportsCustomHeaders", "Client mirrors at least one annotated parameter", nil)
	hasParam := false
	for name := range headers {
		if strings.HasPrefix(strings.ToLower(name), "mcp-param-") {
			hasParam = true
			break
		}
	}
	if !hasParam {
		support.Status, support.ErrorMessage = "FAILURE", "Client sent no Mcp-Param headers"
	}
	checks = append(checks, support)
	for _, item := range customHeaderCases {
		value, present := args[item.property]
		if !present || value == nil {
			continue
		}
		checks = append(checks, checkCustomParam(headers, item.header, value, item.kind))
	}
	for _, item := range []string{"FloatVal", "Query"} {
		check := newCheck("sep-2243-client-mirrors-designated-params", "ClientCustomHeaderNoMirror"+item, "Client does not mirror unannotated parameters", nil)
		if values, present := headers[http.CanonicalHeaderKey("Mcp-Param-"+item)]; present {
			check.Status, check.ErrorMessage = "FAILURE", fmt.Sprintf("unexpected Mcp-Param-%s header: %q", item, values)
		}
		checks = append(checks, check)
	}
	return checks
}

func checkCustomParam(headers http.Header, name string, body any, kind string) Check {
	expected := fmt.Sprint(body)
	if kind == "boolean" {
		if value, ok := body.(bool); ok {
			expected = strconv.FormatBool(value)
		}
	}
	unsafe := needsCustomHeaderBase64(expected)
	id := "sep-2243-client-mirrors-designated-params"
	if unsafe {
		id = "sep-2243-client-base64-unsafe"
	} else if kind == "integer" || kind == "number" || kind == "boolean" {
		id = "sep-2243-client-encode-values"
	}
	check := newCheck(id, "ClientCustomHeader_"+name, "Client sends matching Mcp-Param-"+name, nil)
	values, present := headers[http.CanonicalHeaderKey("Mcp-Param-"+name)]
	if !present {
		check.Status, check.ErrorMessage = "FAILURE", "missing Mcp-Param-"+name
		return check
	}
	raw := strings.Join(values, ", ")
	check.Details = map[string]any{"headerName": "Mcp-Param-" + name, "rawHeaderValue": raw, "bodyValue": body, "valueType": kind, "needsBase64": unsafe}
	decoded := raw
	wrapped := strings.HasPrefix(raw, "=?base64?") && strings.HasSuffix(raw, "?=")
	if unsafe && !wrapped {
		check.Status, check.ErrorMessage = "FAILURE", "unsafe value requires Base64 wrapper"
		return check
	}
	if wrapped {
		bytes, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(strings.TrimPrefix(raw, "=?base64?"), "?="))
		if err != nil {
			check.Status, check.ErrorMessage = "FAILURE", "invalid Base64 wrapper: "+err.Error()
			return check
		}
		decoded = string(bytes)
	}
	if kind == "integer" || kind == "number" {
		got, err1 := strconv.ParseFloat(decoded, 64)
		want, err2 := strconv.ParseFloat(expected, 64)
		if err1 != nil || err2 != nil || math.Abs(got-want) > 1e-9 {
			check.Status, check.ErrorMessage = "FAILURE", fmt.Sprintf("numeric value %q does not match %q", decoded, expected)
		}
	} else if decoded != expected {
		check.Status, check.ErrorMessage = "FAILURE", fmt.Sprintf("header value %q does not match %q", decoded, expected)
	}
	return check
}

func needsCustomHeaderBase64(value string) bool {
	if strings.TrimSpace(value) != value {
		return true
	}
	for _, char := range value {
		if char < 0x20 || char > 0x7e {
			return true
		}
	}
	return false
}
