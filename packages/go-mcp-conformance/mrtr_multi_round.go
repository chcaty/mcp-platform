package mcpconformance

import (
	"context"
	"net/http"
)

// RunMRTRMultiRound ports the three-step evolving requestState fixture.
func RunMRTRMultiRound(ctx context.Context, endpoint, version string, client *http.Client) []Check {
	const tool = "test_input_required_result_multi_round"
	var checks []Check
	params := map[string]any{"name": tool, "arguments": map[string]any{}}
	for round := 1; round <= 3; round++ {
		response, err := sendStatelessRPC(ctx, client, endpoint, version, "tools/call", params, 810+round)
		result := objectField(response.Body, "result")
		id := "sep-2322-multi-round-r" + string(rune('0'+round))
		name := "InputRequiredResultMultiRoundR" + string(rune('0'+round))
		description := "Round 3: Server returns complete result"
		if round == 1 {
			description = "Round 1: Server returns InputRequiredResult with requestState"
		}
		if round == 2 {
			description = "Round 2: Server returns another InputRequiredResult with updated requestState"
		}
		check := newCheck(id, name, description, nil)
		check.Details = map[string]any{"result": result}
		if err != nil {
			check.Status, check.ErrorMessage = "FAILURE", "Failed: "+err.Error()
			checks = append(checks, check)
			break
		}
		if response.Body["error"] != nil {
			check.Status, check.ErrorMessage = "FAILURE", "JSON-RPC error instead of expected result"
			checks = append(checks, check)
			break
		}
		if round == 3 {
			if result == nil || result["resultType"] == "input_required" {
				check.Status, check.ErrorMessage = "FAILURE", "Expected complete result after final retry"
			}
			checks = append(checks, check)
			break
		}
		state, ok := result["requestState"].(string)
		requests := objectField(result, "inputRequests")
		if result["resultType"] != "input_required" || len(requests) == 0 || !ok || state == "" {
			check.Status, check.ErrorMessage = "FAILURE", "Expected InputRequiredResult with inputRequests and requestState"
			checks = append(checks, check)
			break
		}
		if round == 2 && state == params["requestState"] {
			check.Status, check.ErrorMessage = "FAILURE", "Expected new InputRequiredResult with different requestState"
			checks = append(checks, check)
			break
		}
		checks = append(checks, check)
		var key string
		for candidate := range requests {
			key = candidate
			break
		}
		content := map[string]any{"name": "Alice"}
		if round == 2 {
			content = map[string]any{"color": "blue"}
		}
		params = map[string]any{"name": tool, "arguments": map[string]any{}, "requestState": state, "inputResponses": map[string]any{key: map[string]any{"action": "accept", "content": content}}}
	}
	return checks
}
