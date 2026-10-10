package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
)

func headerValidationRequest(ctx context.Context, client *http.Client, endpoint, method string, params map[string]any, id int, changes map[string]string) (rawRPCResult, error) {
	prepared := make(map[string]any, len(params)+1)
	for key, value := range params {
		prepared[key] = value
	}
	prepared["_meta"] = map[string]any{
		"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
		"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "conformance-client", "version": "1.0.0"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}
	return sendRawRPCWithHeaders(ctx, client, endpoint, "2026-07-28", method, prepared, id, changes)
}

func headerAcceptance(id, name, description string, response rawRPCResult, err error) Check {
	check := newCheck(id, name, description, nil)
	if err != nil || response.Status >= 400 || response.Body["error"] != nil {
		check.Status, check.ErrorMessage = "FAILURE", fmt.Sprintf("expected accepted request, got HTTP %d, RPC error %v, transport %v", response.Status, response.Body["error"], err)
	}
	return check
}

func headerRejection(statusID, errorID, name, description string, response rawRPCResult, err error, errorIsWarning bool) []Check {
	status := newCheck(statusID, name, description, nil)
	if err != nil || response.Status != http.StatusBadRequest {
		status.Status, status.ErrorMessage = "FAILURE", fmt.Sprintf("expected HTTP 400, got %d (%v)", response.Status, err)
	}
	code := newCheck(errorID, name+"ErrorCode", description+" returns -32020", nil)
	if err != nil || rpcErrorCode(response.Body) != -32020 {
		code.Status, code.ErrorMessage = "FAILURE", fmt.Sprintf("expected -32020, got %d (%v)", rpcErrorCode(response.Body), err)
		if errorIsWarning && response.Status == http.StatusBadRequest {
			code.Status = "WARNING"
		}
	}
	return []Check{status, code}
}

func headerFixtureTool(ctx context.Context, client *http.Client, endpoint string) ([]map[string]any, error) {
	response, err := sendStatelessRPC(ctx, client, endpoint, "2026-07-28", "tools/list", map[string]any{}, 4201)
	if err != nil {
		return nil, err
	}
	if response.Status >= 400 || rpcErrorCode(response.Body) != 0 || response.Body["result"] == nil {
		return nil, fmt.Errorf("tools/list discovery failed: HTTP %d, RPC error %d", response.Status, rpcErrorCode(response.Body))
	}
	items, _ := objectField(response.Body, "result")["tools"].([]any)
	tools := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if tool, ok := item.(map[string]any); ok {
			tools = append(tools, tool)
		}
	}
	return tools, nil
}

// RunHTTPHeaderValidation ports the upstream SEP-2243 standard-header server fixture.
func RunHTTPHeaderValidation(ctx context.Context, endpoint string, client *http.Client) []Check {
	tools, err := headerFixtureTool(ctx, client, endpoint)
	if err != nil {
		return []Check{failure("sep-2243-server-standard-setup", "HttpHeaderValidationSetup", "Discover server tools", err.Error())}
	}
	checks := []Check{}
	probe := func(name, method string, params map[string]any, changes map[string]string, accept bool, id string) {
		response, err := headerValidationRequest(ctx, client, endpoint, method, params, 4202+len(checks), changes)
		if accept {
			checks = append(checks, headerAcceptance(id, name, name, response, err))
		} else {
			checks = append(checks, headerRejection("sep-2243-server-reject-invalid-headers", "sep-2243-server-reject-error-code", name, name, response, err, true)...)
		}
	}
	probe("ServerRejectsMismatchedMethodHeader", "tools/list", map[string]any{}, map[string]string{"Mcp-Method": "prompts/list"}, false, "")
	probe("ServerRejectsMissingMethodHeader", "tools/list", map[string]any{}, map[string]string{"-Mcp-Method": ""}, false, "")
	if len(tools) > 0 {
		name, _ := tools[0]["name"].(string)
		params := map[string]any{"name": name, "arguments": map[string]any{}}
		probe("ServerRejectsMismatchedNameHeader", "tools/call", params, map[string]string{"Mcp-Name": "wrong_tool_name"}, false, "")
		probe("ServerAcceptsWhitespaceHeaderValue", "tools/call", params, map[string]string{"Mcp-Name": "  " + name + "  "}, true, "sep-2243-server-accepts-whitespace-header-value")
		probe("ServerRejectsMissingNameHeader", "tools/call", params, map[string]string{"-Mcp-Name": ""}, false, "")
	} else {
		for _, name := range []string{"ServerRejectsMismatchedNameHeader", "ServerAcceptsWhitespaceHeaderValue", "ServerRejectsMissingNameHeader"} {
			checks = append(checks, failure("sep-2243-server-reject-invalid-headers", name, name, "server lists no tools"))
		}
	}
	probe("ServerAcceptsLowercaseHeaderName", "tools/list", map[string]any{}, map[string]string{"mcp-method": "tools/list"}, true, "sep-2243-header-name-case-insensitive")
	probe("ServerAcceptsUppercaseHeaderName", "tools/list", map[string]any{}, map[string]string{"MCP-METHOD": "tools/list"}, true, "sep-2243-header-name-case-insensitive")
	probe("ServerRejectsCaseMismatchValue", "tools/list", map[string]any{}, map[string]string{"Mcp-Method": "TOOLS/LIST"}, false, "")
	return checks
}

// RunHTTPCustomHeaderValidation ports the upstream SEP-2243 custom-header fixture.
func RunHTTPCustomHeaderValidation(ctx context.Context, endpoint string, client *http.Client) []Check {
	tools, err := headerFixtureTool(ctx, client, endpoint)
	if err != nil {
		return []Check{failure("sep-2243-server-custom-setup", "HttpCustomHeaderServerValidationSetup", "Discover annotated tool", err.Error())}
	}
	declared := []string{"sep-2243-server-decode-base64", "sep-2243-server-validate-param-match", "sep-2243-server-reject-invalid-param-chars", "sep-2243-server-reject-param-mismatch"}
	var toolName, paramName, suffix string
	var schema map[string]any
	for _, tool := range tools {
		candidate := objectField(tool, "inputSchema")
		for name, raw := range objectField(candidate, "properties") {
			definition, _ := raw.(map[string]any)
			if header, ok := definition["x-mcp-header"].(string); ok && header != "" && definition["type"] == "string" {
				toolName, _ = tool["name"].(string)
				paramName, suffix, schema = name, header, candidate
				break
			}
		}
		if toolName != "" {
			break
		}
	}
	if toolName == "" {
		checks := []Check{failure("sep-2243-server-no-xmcp-tool", "HttpCustomHeaderServerNoTool", "Find string x-mcp-header parameter", "server exposes no string x-mcp-header tool parameter")}
		for _, id := range declared {
			checks = append(checks, failure(id, "NotTestable", id, "no annotated tool parameter"))
		}
		return checks
	}
	defaultArgs := map[string]any{}
	defaultHeaders := map[string]string{}
	required, _ := schema["required"].([]any)
	for _, raw := range required {
		name, _ := raw.(string)
		if name == "" || name == paramName {
			continue
		}
		definition := objectField(objectField(schema, "properties"), name)
		var value any = "test-default"
		switch definition["type"] {
		case "number", "integer":
			value = 0
		case "boolean":
			value = false
		}
		defaultArgs[name] = value
		if header, ok := definition["x-mcp-header"].(string); ok && header != "" {
			defaultHeaders["Mcp-Param-"+header] = fmt.Sprint(value)
		}
	}
	checks := []Check{}
	caseProbe := func(name, bodyValue, headerValue string, includeHeader, accept bool, id string) {
		args := make(map[string]any, len(defaultArgs)+1)
		for key, value := range defaultArgs {
			args[key] = value
		}
		args[paramName] = bodyValue
		headers := make(map[string]string, len(defaultHeaders)+1)
		for key, value := range defaultHeaders {
			headers[key] = value
		}
		if includeHeader {
			headers["Mcp-Param-"+suffix] = headerValue
		}
		response, err := headerValidationRequest(ctx, client, endpoint, "tools/call", map[string]any{"name": toolName, "arguments": args}, 4301+len(checks), headers)
		if accept {
			checks = append(checks, headerAcceptance(id, name, name, response, err))
		} else {
			checks = append(checks, headerRejection(id, "sep-2243-server-reject-param-mismatch", name, name, response, err, false)...)
		}
	}
	caseProbe("ServerAcceptsValidBase64", "Hello", "=?base64?SGVsbG8=?=", true, true, "sep-2243-server-decode-base64")
	caseProbe("ServerRejectsInvalidBase64Padding", "Hello", "=?base64?SGVsbG8?=", true, false, "sep-2243-server-reject-invalid-param-chars")
	caseProbe("ServerRejectsInvalidBase64Chars", "Hello", "=?base64?SGVs!!!bG8=?=", true, false, "sep-2243-server-reject-invalid-param-chars")
	caseProbe("ServerLiteralMissingBase64Prefix", "SGVsbG8=", "SGVsbG8=", true, true, "sep-2243-server-validate-param-match")
	caseProbe("ServerLiteralMissingBase64Suffix", "=?base64?SGVsbG8=", "=?base64?SGVsbG8=", true, true, "sep-2243-server-validate-param-match")
	caseProbe("ServerRejectsMissingCustomHeader", "test-value", "", false, false, "sep-2243-server-validate-param-match")
	return checks
}
