package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
)

// RunMRTRState ports the official requestState round-trip scenario.
func RunMRTRState(ctx context.Context, endpoint, version string, client *http.Client) []Check {
	const tool = "test_input_required_result_request_state"
	first, err := sendStatelessRPC(ctx, client, endpoint, version, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{}}, 710)
	result := objectField(first.Body, "result")
	incomplete := newCheck("sep-2322-request-state-incomplete", "InputRequiredResultRequestStateIncomplete", "Server returns InputRequiredResult with inputRequests and requestState", nil)
	incomplete.Details = map[string]any{"result": result}
	requests := objectField(result, "inputRequests")
	state, stateOK := result["requestState"].(string)
	var key string
	for candidate := range requests {
		key = candidate
		break
	}
	switch {
	case err != nil:
		incomplete.Status, incomplete.ErrorMessage = "FAILURE", "Failed: "+err.Error()
	case first.Body["error"] != nil:
		incomplete.Status, incomplete.ErrorMessage = "FAILURE", fmt.Sprintf("JSON-RPC error: %v", objectField(first.Body, "error")["message"])
	case result["resultType"] != "input_required":
		incomplete.Status, incomplete.ErrorMessage = "FAILURE", "Expected InputRequiredResult"
	case !stateOK || state == "":
		incomplete.Status, incomplete.ErrorMessage = "FAILURE", "InputRequiredResult missing string requestState"
	case key == "":
		incomplete.Status, incomplete.ErrorMessage = "FAILURE", "InputRequiredResult missing inputRequests"
	}
	if incomplete.Status != "SUCCESS" {
		return []Check{incomplete}
	}
	second, err := sendStatelessRPC(ctx, client, endpoint, version, "tools/call", map[string]any{
		"name": tool, "arguments": map[string]any{}, "requestState": state,
		"inputResponses": map[string]any{key: map[string]any{"action": "accept", "content": map[string]any{"ok": true}}},
	}, 711)
	completed := objectField(second.Body, "result")
	complete := newCheck("sep-2322-request-state-complete", "InputRequiredResultRequestStateComplete", "Server validates echoed requestState and returns complete result", nil)
	complete.Details = map[string]any{"result": completed}
	if err != nil {
		complete.Status, complete.ErrorMessage = "FAILURE", "Failed: "+err.Error()
	} else if second.Body["error"] != nil {
		complete.Status, complete.ErrorMessage = "FAILURE", fmt.Sprintf("JSON-RPC error: %v", objectField(second.Body, "error")["message"])
	} else if completed == nil || completed["resultType"] == "input_required" {
		complete.Status, complete.ErrorMessage = "FAILURE", "Expected complete result after retry with requestState"
	}
	return []Check{incomplete, complete}
}

// RunMRTRMultipleInputs ports the official three-capability inputRequests
// scenario and answers every named input request using its declared method.
func RunMRTRMultipleInputs(ctx context.Context, endpoint, version string, client *http.Client) []Check {
	const tool = "test_input_required_result_multiple_inputs"
	first, err := sendStatelessRPC(ctx, client, endpoint, version, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{}}, 720)
	result := objectField(first.Body, "result")
	requests := objectField(result, "inputRequests")
	incomplete := newCheck("sep-2322-multiple-inputs-incomplete", "InputRequiredResultMultipleInputsIncomplete", "Server returns InputRequiredResult with multiple inputRequests of different types", nil)
	incomplete.Details = map[string]any{"result": result}
	methods := map[string]bool{}
	for _, request := range requests {
		if object, ok := request.(map[string]any); ok {
			if method, ok := object["method"].(string); ok {
				methods[method] = true
			}
		}
	}
	switch {
	case err != nil:
		incomplete.Status, incomplete.ErrorMessage = "FAILURE", "Failed: "+err.Error()
	case first.Body["error"] != nil:
		incomplete.Status, incomplete.ErrorMessage = "FAILURE", fmt.Sprintf("JSON-RPC error: %v", objectField(first.Body, "error")["message"])
	case result["resultType"] != "input_required":
		incomplete.Status, incomplete.ErrorMessage = "FAILURE", "Expected InputRequiredResult"
	case len(requests) < 3:
		incomplete.Status, incomplete.ErrorMessage = "FAILURE", fmt.Sprintf("Expected at least 3 inputRequests, got %d", len(requests))
	case result["requestState"] == nil || result["requestState"] == "":
		incomplete.Status, incomplete.ErrorMessage = "FAILURE", "InputRequiredResult missing requestState"
	case !methods["elicitation/create"] || !methods["sampling/createMessage"] || !methods["roots/list"]:
		incomplete.Status, incomplete.ErrorMessage = "FAILURE", "Expected elicitation/create, sampling/createMessage, and roots/list inputRequests"
	}
	if incomplete.Status != "SUCCESS" {
		return []Check{incomplete}
	}
	responses := map[string]any{}
	for key, raw := range requests {
		req, _ := raw.(map[string]any)
		switch req["method"] {
		case "elicitation/create":
			responses[key] = map[string]any{"action": "accept", "content": map[string]any{"name": "Alice"}}
		case "sampling/createMessage":
			responses[key] = map[string]any{"role": "assistant", "content": map[string]any{"type": "text", "text": "Hello there!"}, "model": "test-model", "stopReason": "endTurn"}
		case "roots/list":
			responses[key] = map[string]any{"roots": []map[string]any{{"uri": "file:///test/root", "name": "Test Root"}}}
		}
	}
	params := map[string]any{"name": tool, "arguments": map[string]any{}, "inputResponses": responses}
	if state, ok := result["requestState"]; ok {
		params["requestState"] = state
	}
	second, err := sendStatelessRPC(ctx, client, endpoint, version, "tools/call", params, 721)
	completed := objectField(second.Body, "result")
	complete := newCheck("sep-2322-multiple-inputs-complete", "InputRequiredResultMultipleInputsComplete", "Server returns complete result after all inputResponses are provided", nil)
	complete.Details = map[string]any{"result": completed}
	if err != nil {
		complete.Status, complete.ErrorMessage = "FAILURE", "Failed: "+err.Error()
	} else if second.Body["error"] != nil {
		complete.Status, complete.ErrorMessage = "FAILURE", fmt.Sprintf("JSON-RPC error: %v", objectField(second.Body, "error")["message"])
	} else if completed == nil || completed["resultType"] == "input_required" {
		complete.Status, complete.ErrorMessage = "FAILURE", "Expected complete result after providing all inputResponses"
	}
	return []Check{incomplete, complete}
}
