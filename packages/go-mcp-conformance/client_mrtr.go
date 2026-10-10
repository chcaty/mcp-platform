package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
)

var clientMRTRCheckIDs = []string{
	"sep-2322-client-request-state-echoed",
	"sep-2322-client-jsonrpc-id-different",
	"sep-2322-client-no-state-omitted",
	"sep-2322-client-parallel-isolation",
	"sep-2322-default-result-type-complete",
}

// RunClientMRTR ports the SEP-2322 client fixture for request state and retries.
func RunClientMRTR(ctx context.Context, process ClientProcess) []Check {
	if process.Executable == "" {
		return []Check{failure(clientMRTRCheckIDs[0], "MRTRClientRequestStateEchoed", "Client completes MRTR flow", "client executable is required")}
	}
	return runClientMRTR(ctx, func(ctx context.Context, url string) error {
		return runClientProcess(ctx, process, "sep-2322-client-request-state", "2026-07-28", url)
	})
}

func runClientMRTR(ctx context.Context, drive func(context.Context, string) error) []Check {
	var mu sync.Mutex
	checks := map[string]Check{}
	var originalID any
	var sentState string
	elicitation := func(message string) map[string]any {
		return map[string]any{
			"resultType": "input_required",
			"inputRequests": map[string]any{"confirm": map[string]any{
				"method": "elicitation/create",
				"params": map[string]any{"message": message, "requestedSchema": map[string]any{
					"type": "object", "properties": map[string]any{"confirmed": map[string]any{"type": "boolean", "description": "Confirm?"}},
				}},
			}},
		}
	}
	complete := func(message string) map[string]any {
		return map[string]any{"resultType": "complete", "content": []map[string]string{{"type": "text", "text": message}}}
	}
	handler := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/mcp" || request.Method != http.MethodPost {
			writer.WriteHeader(http.StatusNotFound)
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
			writer.WriteHeader(http.StatusNoContent)
			return
		}
		result := complete("ok")
		mu.Lock()
		switch rpc.Method {
		case "server/discover":
			result = map[string]any{"resultType": "complete", "ttlMs": 0, "cacheScope": "private", "supportedVersions": []string{"2026-07-28"}, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "mrtr-mock-server", "version": "1.0.0"}}
		case "tools/list":
			result = map[string]any{"resultType": "complete", "ttlMs": 0, "cacheScope": "private", "tools": clientMRTRTools()}
		case "tools/call":
			name, _ := rpc.Params["name"].(string)
			_, hasResponses := rpc.Params["inputResponses"]
			state, hasState := rpc.Params["requestState"]
			switch name {
			case "test_mrtr_echo_state":
				if !hasResponses {
					originalID = rpc.ID
					encodedState, _ := json.Marshal(map[string]any{"nonce": "go-fixture", "originalId": rpc.ID})
					sentState = string(encodedState)
					result = elicitation("Please confirm to continue")
					result["requestState"] = sentState
				} else {
					stateCheck := newCheck(clientMRTRCheckIDs[0], "MRTRClientRequestStateEchoed", "Client echoes exact requestState on retry", nil)
					if !hasState || state != sentState {
						stateCheck.Status, stateCheck.ErrorMessage = "FAILURE", "requestState was absent or changed"
					}
					stateCheck.Details = map[string]any{"requestStateSent": sentState, "requestStateReceived": state, "originalId": originalID}
					checks[stateCheck.ID] = stateCheck
					idCheck := newCheck(clientMRTRCheckIDs[1], "MRTRClientJsonRpcIdDifferent", "Retry uses a different JSON-RPC id", nil)
					if reflect.DeepEqual(rpc.ID, originalID) {
						idCheck.Status, idCheck.ErrorMessage = "FAILURE", "retry reused the original JSON-RPC id"
					}
					idCheck.Details = map[string]any{"originalId": originalID, "retryId": rpc.ID}
					checks[idCheck.ID] = idCheck
					result = complete("echo-state-ok")
				}
			case "test_mrtr_no_state":
				if !hasResponses {
					result = elicitation("Please confirm to continue (no state test)")
				} else {
					check := newCheck(clientMRTRCheckIDs[2], "MRTRClientNoStateOmitted", "Client omits state when server sent none", nil)
					if hasState {
						check.Status, check.ErrorMessage = "FAILURE", "client included unsolicited requestState"
					}
					check.Details = map[string]any{"requestStateReceived": state}
					checks[check.ID] = check
					result = complete("no-state-ok")
				}
			case "test_mrtr_unrelated":
				check := newCheck(clientMRTRCheckIDs[3], "MRTRClientParallelIsolation", "Unrelated request carries no MRTR state", nil)
				if hasResponses || hasState {
					check.Status, check.ErrorMessage = "FAILURE", "unrelated tool call carried inputResponses or requestState"
				}
				check.Details = map[string]any{"inputResponsesReceived": rpc.Params["inputResponses"], "requestStateReceived": state}
				checks[check.ID] = check
				result = complete("unrelated-ok")
			case "test_mrtr_no_result_type":
				check := newCheck(clientMRTRCheckIDs[4], "DefaultResultTypeComplete", "Missing resultType defaults to complete", nil)
				if hasResponses {
					check.Status, check.ErrorMessage = "FAILURE", "client retried a response without resultType"
					result = complete("unexpected-retry")
				} else {
					result = map[string]any{"content": []map[string]string{{"type": "text", "text": "no-result-type-test-ok"}}}
				}
				checks[check.ID] = check
			}
		case "elicitation/create":
			result = map[string]any{"resultType": "complete", "action": "accept", "content": map[string]any{"confirmed": true}}
		}
		mu.Unlock()
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	driveErr := drive(ctx, server.URL+"/mcp")
	mu.Lock()
	defer mu.Unlock()
	output := make([]Check, 0, len(clientMRTRCheckIDs))
	for _, id := range clientMRTRCheckIDs {
		check, found := checks[id]
		if !found {
			check = newCheck(id, id, "MRTR client check: "+id, nil)
			check.Status, check.ErrorMessage = "FAILURE", "Tool was not called or MRTR flow was incomplete"
		}
		if driveErr != nil {
			if check.Details == nil {
				check.Details = map[string]any{}
			}
			check.Details["processError"] = driveErr.Error()
		}
		output = append(output, check)
	}
	return output
}

func clientMRTRTools() []map[string]any {
	names := []string{"test_mrtr_echo_state", "test_mrtr_no_state", "test_mrtr_unrelated", "test_mrtr_no_result_type"}
	tools := make([]map[string]any, 0, len(names))
	for _, name := range names {
		tools = append(tools, map[string]any{"name": name, "description": "MRTR client conformance fixture", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "required": []string{}}})
	}
	return tools
}
