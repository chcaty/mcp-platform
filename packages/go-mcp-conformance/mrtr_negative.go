package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
)

// RunMRTRTamperedState verifies that modified opaque requestState is rejected.
func RunMRTRTamperedState(ctx context.Context, endpoint, version string, client *http.Client) Check {
	check := newCheck("sep-2322-reject-tampered-state", "RejectTamperedState", "Server rejects tampered requestState with error", nil)
	const tool = "test_input_required_result_tampered_state"
	first, err := sendStatelessRPC(ctx, client, endpoint, version, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{}}, 770)
	result := objectField(first.Body, "result")
	if err != nil || first.Body["error"] != nil || result["resultType"] != "input_required" {
		check.Status, check.ErrorMessage = "FAILURE", "Prerequisite failed: could not get initial InputRequiredResult with requestState"
		return check
	}
	state, ok := result["requestState"].(string)
	if !ok || state == "" {
		check.Status, check.ErrorMessage = "FAILURE", "Server did not include requestState in InputRequiredResult"
		return check
	}
	var key string
	for candidate := range objectField(result, "inputRequests") {
		key = candidate
		break
	}
	if key == "" {
		check.Status, check.ErrorMessage = "FAILURE", "InputRequiredResult missing inputRequests"
		return check
	}
	second, err := sendStatelessRPC(ctx, client, endpoint, version, "tools/call", map[string]any{
		"name": tool, "arguments": map[string]any{}, "requestState": state + "-TAMPERED",
		"inputResponses": map[string]any{key: map[string]any{"action": "accept", "content": map[string]any{"ok": true}}},
	}, 771)
	check.Details = map[string]any{"tamperedResponse": second.Body}
	if err != nil {
		check.Status, check.ErrorMessage = "FAILURE", "Failed: "+err.Error()
	} else if second.Body["error"] == nil {
		check.Status, check.ErrorMessage = "FAILURE", "Server did not return a JSON-RPC error for tampered requestState"
	}
	return check
}

// RunMRTRCapability checks the server's sampling-only inputRequests when the
// client deliberately omits elicitation capability.
func RunMRTRCapability(ctx context.Context, endpoint, version string, client *http.Client) Check {
	check := newCheck("sep-2322-respect-client-capabilities", "RespectClientCapabilities", "Server only includes inputRequests for declared client capabilities", nil)
	response, err := sendStatelessRPC(ctx, client, endpoint, version, "tools/call", map[string]any{
		"name": "test_input_required_result_capabilities", "arguments": map[string]any{},
		"_meta": map[string]any{"io.modelcontextprotocol/clientCapabilities": map[string]any{"sampling": map[string]any{}}},
	}, 780)
	result := objectField(response.Body, "result")
	check.Details = map[string]any{"result": result}
	switch {
	case err != nil:
		check.Status, check.ErrorMessage = "FAILURE", "Failed: "+err.Error()
	case response.Body["error"] != nil:
		check.Status, check.ErrorMessage = "FAILURE", fmt.Sprintf("JSON-RPC error: %v", objectField(response.Body, "error")["message"])
	case result["resultType"] != "input_required":
		check.Status, check.ErrorMessage = "FAILURE", "Expected InputRequiredResult with sampling-only inputRequests"
	default:
		requests := objectField(result, "inputRequests")
		if len(requests) == 0 {
			check.Status, check.ErrorMessage = "FAILURE", "No inputRequests, so capability restriction was not exercised"
			check.Details["untestable"] = true
		}
		for key, raw := range requests {
			if request, ok := raw.(map[string]any); ok && request["method"] == "elicitation/create" {
				check.Status, check.ErrorMessage = "FAILURE", fmt.Sprintf("Server included elicitation/create inputRequest %q without declared capability", key)
			}
		}
	}
	return check
}

// RunMRTRExtraParams ports the SHOULD-level unknown inputResponses behavior.
func RunMRTRExtraParams(ctx context.Context, endpoint, version string, client *http.Client) Check {
	check := newCheck("sep-2322-ignore-unexpected-params", "IgnoreUnexpectedParams", "Server ignores extra unrecognized keys in inputResponses", nil)
	response, err := sendStatelessRPC(ctx, client, endpoint, version, "tools/call", map[string]any{
		"name": "test_input_required_result_elicitation", "arguments": map[string]any{},
		"inputResponses": map[string]any{
			"user_name":          map[string]any{"action": "accept", "content": map[string]any{"name": "Alice"}},
			"unknown_extra_key":  map[string]any{"action": "accept", "content": map[string]any{"foo": "bar"}},
			"another_unexpected": map[string]any{"action": "accept", "content": map[string]any{"baz": 123}},
		},
	}, 790)
	result := objectField(response.Body, "result")
	check.Details = map[string]any{"result": result}
	if err != nil {
		check.Status, check.ErrorMessage = "WARNING", "Failed: "+err.Error()
	} else if response.Body["error"] != nil {
		check.Status, check.ErrorMessage = "WARNING", "Server returned JSON-RPC error when extra params were included"
	} else if result == nil || result["resultType"] == "input_required" {
		check.Status, check.ErrorMessage = "WARNING", "Server did not return complete result with valid inputResponses and extra keys"
	}
	return check
}

// RunMRTRValidateInput ports both malformed inputResponses probes.
func RunMRTRValidateInput(ctx context.Context, endpoint, version string, client *http.Client) []Check {
	probes := []struct {
		id, name, description string
		response              any
		rpcID                 int
	}{
		{"sep-2322-validate-input-responses", "ValidateInputResponses", "Server validates InputResponses structure", map[string]any{"user_name": 12345}, 800},
		{"sep-2322-error-on-protocol-error", "ErrorOnProtocolError", "Server returns JSON-RPC error for protocol-level input errors", nil, 801},
	}
	var checks []Check
	for _, probe := range probes {
		check := newCheck(probe.id, probe.name, probe.description, nil)
		response, err := sendStatelessRPC(ctx, client, endpoint, version, "tools/call", map[string]any{
			"name": "test_input_required_result_elicitation", "arguments": map[string]any{}, "inputResponses": probe.response,
		}, probe.rpcID)
		result := objectField(response.Body, "result")
		check.Details = map[string]any{"result": result, "error": response.Body["error"]}
		if err != nil {
			check.Status, check.ErrorMessage = "WARNING", "Failed: "+err.Error()
		} else if response.Body["error"] == nil && result != nil && result["resultType"] != "input_required" {
			check.Status, check.ErrorMessage = "WARNING", "Server accepted invalid inputResponses and returned complete result"
		}
		checks = append(checks, check)
	}
	return checks
}
