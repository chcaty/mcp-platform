package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
)

// RunMRTRMissingResponse ports the SHOULD-level re-request behavior.
func RunMRTRMissingResponse(ctx context.Context, endpoint, version string, client *http.Client) Check {
	check := newCheck("sep-2322-missing-response-rerequests", "InputRequiredResultMissingResponseRerequests", "Server re-requests missing inputResponses via new InputRequiredResult", nil)
	response, err := sendStatelessRPC(ctx, client, endpoint, version, "tools/call", map[string]any{
		"name": "test_input_required_result_elicitation", "arguments": map[string]any{},
		"inputResponses": map[string]any{"wrong_key": map[string]any{"action": "accept", "content": map[string]any{"data": "wrong"}}},
	}, 730)
	result := objectField(response.Body, "result")
	check.Details = map[string]any{"result": result}
	if err != nil {
		check.Status, check.ErrorMessage = "WARNING", "Failed: "+err.Error()
	} else if response.Body["error"] != nil {
		check.Status, check.ErrorMessage = "WARNING", "Server returned JSON-RPC error instead of re-requesting via InputRequiredResult"
	} else if result["resultType"] != "input_required" {
		check.Status, check.ErrorMessage = "WARNING", "Expected InputRequiredResult re-requesting missing information"
	}
	return check
}

// RunMRTRNonTool ports the prompts/get two-round InputRequiredResult flow.
func RunMRTRNonTool(ctx context.Context, endpoint, version string, client *http.Client) []Check {
	const prompt = "test_input_required_result_prompt"
	first, err := sendStatelessRPC(ctx, client, endpoint, version, "prompts/get", map[string]any{"name": prompt}, 740)
	result := objectField(first.Body, "result")
	requests := objectField(result, "inputRequests")
	incomplete := newCheck("sep-2322-non-tool-incomplete", "InputRequiredResultNonToolIncomplete", "prompts/get returns InputRequiredResult with inputRequests", nil)
	incomplete.Details = map[string]any{"result": result}
	if err != nil {
		incomplete.Status, incomplete.ErrorMessage = "FAILURE", "Failed: "+err.Error()
	} else if first.Body["error"] != nil {
		incomplete.Status, incomplete.ErrorMessage = "FAILURE", fmt.Sprintf("JSON-RPC error: %v", objectField(first.Body, "error")["message"])
	} else if result["resultType"] != "input_required" || requests == nil {
		incomplete.Status, incomplete.ErrorMessage = "FAILURE", "Expected InputRequiredResult from prompts/get with inputRequests"
	}
	if incomplete.Status != "SUCCESS" {
		return []Check{incomplete}
	}
	var key string
	for candidate := range requests {
		key = candidate
		break
	}
	params := map[string]any{"name": prompt, "inputResponses": map[string]any{key: map[string]any{"action": "accept", "content": map[string]any{"context": "test context"}}}}
	if state, ok := result["requestState"]; ok {
		params["requestState"] = state
	}
	second, err := sendStatelessRPC(ctx, client, endpoint, version, "prompts/get", params, 741)
	completed := objectField(second.Body, "result")
	complete := newCheck("sep-2322-non-tool-complete", "InputRequiredResultNonToolComplete", "prompts/get returns complete GetPromptResult after inputResponses", nil)
	complete.Details = map[string]any{"result": completed}
	if err != nil {
		complete.Status, complete.ErrorMessage = "FAILURE", "Failed: "+err.Error()
	} else if second.Body["error"] != nil {
		complete.Status, complete.ErrorMessage = "FAILURE", fmt.Sprintf("JSON-RPC error: %v", objectField(second.Body, "error")["message"])
	} else if completed == nil || completed["resultType"] == "input_required" || completed["messages"] == nil {
		complete.Status, complete.ErrorMessage = "FAILURE", "Expected complete GetPromptResult with messages"
	}
	return []Check{incomplete, complete}
}

// RunMRTRResultType checks explicit resultType presence in the raw response.
func RunMRTRResultType(ctx context.Context, endpoint, version string, client *http.Client) Check {
	check := newCheck("sep-2322-result-type-included", "ResultTypeIncluded", "Server includes resultType field in InputRequiredResult response", nil)
	response, err := sendStatelessRPC(ctx, client, endpoint, version, "tools/call", map[string]any{"name": "test_input_required_result_elicitation", "arguments": map[string]any{}}, 750)
	result := objectField(response.Body, "result")
	check.Details = map[string]any{"result": result}
	if err != nil {
		check.Status, check.ErrorMessage = "FAILURE", "Failed: "+err.Error()
	} else if response.Body["error"] != nil {
		check.Status, check.ErrorMessage = "FAILURE", fmt.Sprintf("JSON-RPC error: %v", objectField(response.Body, "error")["message"])
	} else if result == nil {
		check.Status, check.ErrorMessage = "FAILURE", "No result in response"
	} else if value, ok := result["resultType"]; !ok {
		check.Status, check.ErrorMessage = "FAILURE", "resultType field is missing from response"
	} else if value != "input_required" {
		check.Status, check.ErrorMessage = "FAILURE", fmt.Sprintf("Expected resultType input_required, got %v", value)
	}
	return check
}

// RunMRTRUnsupportedMethods ensures list methods never return input_required.
func RunMRTRUnsupportedMethods(ctx context.Context, endpoint, version string, client *http.Client) Check {
	check := newCheck("sep-2322-not-on-unsupported-requests", "NotOnUnsupportedRequests", "Server does not return InputRequiredResult on unsupported methods", nil)
	for index, method := range []string{"tools/list", "prompts/list"} {
		response, err := sendStatelessRPC(ctx, client, endpoint, version, method, nil, 760+index)
		if err != nil {
			check.Status, check.ErrorMessage = "FAILURE", "Failed: "+err.Error()
			break
		}
		if objectField(response.Body, "result")["resultType"] == "input_required" {
			check.Status, check.ErrorMessage = "FAILURE", method+" returned InputRequiredResult but is not supported for MRTR"
			break
		}
	}
	return check
}
