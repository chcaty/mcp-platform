package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
)

type mrtrBasicCase struct {
	slug, tool, key, method, title string
	response                       map[string]any
	contentRequired                bool
}

// RunMRTRBasic ports the three two-round SEP-2322 fixture scenarios for
// elicitation, sampling, and roots/list.
func RunMRTRBasic(ctx context.Context, endpoint, version string, client *http.Client) []Check {
	cases := []mrtrBasicCase{
		{
			slug: "elicitation", tool: "test_input_required_result_elicitation", key: "user_name", method: "elicitation/create", title: "Elicitation", contentRequired: true,
			response: map[string]any{"action": "accept", "content": map[string]any{"name": "Alice"}},
		},
		{
			slug: "sampling", tool: "test_input_required_result_sampling", method: "sampling/createMessage", title: "Sampling",
			response: map[string]any{"role": "assistant", "content": map[string]any{"type": "text", "text": "The capital of France is Paris."}, "model": "test-model", "stopReason": "endTurn"},
		},
		{
			slug: "list-roots", tool: "test_input_required_result_list_roots", method: "roots/list", title: "ListRoots",
			response: map[string]any{"roots": []map[string]any{{"uri": "file:///test/root", "name": "Test Root"}}},
		},
	}
	var checks []Check
	for index, item := range cases {
		first, err := sendStatelessRPC(ctx, client, endpoint, version, "tools/call", map[string]any{"name": item.tool, "arguments": map[string]any{}}, 700+index*2)
		result := objectField(first.Body, "result")
		incomplete := newCheck("sep-2322-"+item.slug+"-incomplete", "InputRequiredResult"+item.title+"Incomplete", "Server returns InputRequiredResult with "+item.method+" inputRequest", nil)
		incomplete.Details = map[string]any{"result": result}
		var key string
		switch {
		case err != nil:
			incomplete.Status, incomplete.ErrorMessage = "FAILURE", "Failed: "+err.Error()
		case first.Body["error"] != nil:
			incomplete.Status, incomplete.ErrorMessage = "FAILURE", fmt.Sprintf("JSON-RPC error: %v", objectField(first.Body, "error")["message"])
		case result["resultType"] != "input_required":
			incomplete.Status, incomplete.ErrorMessage = "FAILURE", "Expected InputRequiredResult with resultType input_required"
		default:
			requests := objectField(result, "inputRequests")
			if item.key != "" {
				key = item.key
			} else {
				for candidate := range requests {
					key = candidate
					break
				}
			}
			if key == "" || requests[key] == nil {
				incomplete.Status, incomplete.ErrorMessage = "FAILURE", "inputRequests missing expected key"
			} else if request, ok := requests[key].(map[string]any); !ok || request["method"] != item.method {
				incomplete.Status, incomplete.ErrorMessage = "FAILURE", fmt.Sprintf("Expected inputRequest method %q", item.method)
			}
		}
		checks = append(checks, incomplete)
		if incomplete.Status != "SUCCESS" {
			continue
		}
		params := map[string]any{"name": item.tool, "arguments": map[string]any{}, "inputResponses": map[string]any{key: item.response}}
		if state, ok := result["requestState"]; ok {
			params["requestState"] = state
		}
		second, err := sendStatelessRPC(ctx, client, endpoint, version, "tools/call", params, 701+index*2)
		completed := objectField(second.Body, "result")
		complete := newCheck("sep-2322-"+item.slug+"-complete", "InputRequiredResult"+item.title+"Complete", "Server returns complete result after retry with inputResponses", nil)
		complete.Details = map[string]any{"result": completed}
		switch {
		case err != nil:
			complete.Status, complete.ErrorMessage = "FAILURE", "Failed: "+err.Error()
		case second.Body["error"] != nil:
			complete.Status, complete.ErrorMessage = "FAILURE", fmt.Sprintf("JSON-RPC error: %v", objectField(second.Body, "error")["message"])
		case completed == nil || completed["resultType"] == "input_required":
			complete.Status, complete.ErrorMessage = "FAILURE", "Expected complete result after retry with inputResponses"
		case item.contentRequired:
			content, ok := completed["content"].([]any)
			if !ok || len(content) == 0 {
				complete.Status, complete.ErrorMessage = "FAILURE", "Complete result missing content array"
			}
		}
		checks = append(checks, complete)
	}
	return checks
}
