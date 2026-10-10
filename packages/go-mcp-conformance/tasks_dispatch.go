package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// RunTasksDispatch ports the SEP-2663 dispatch and response-envelope fixture.
func RunTasksDispatch(ctx context.Context, endpoint string, client *http.Client) []Check {
	checks := make([]Check, 0, 8)
	add := func(id, name, description string, err error) {
		check := newCheck(id, name, description, nil)
		if err != nil {
			check.Status, check.ErrorMessage = "FAILURE", err.Error()
		}
		checks = append(checks, check)
	}
	request := func(method string, params map[string]any, id int) (map[string]any, error) {
		response, err := taskRequest(ctx, client, endpoint, method, params, id)
		if err != nil {
			return nil, err
		}
		if code := rpcErrorCode(response.Body); code != 0 {
			return nil, fmt.Errorf("%s returned JSON-RPC error %d", method, code)
		}
		return objectField(response.Body, "result"), nil
	}
	for i, item := range []struct{ method, id, name string }{
		{"tasks/result", "sep-2663-tasks-result-removed-method-not-found", "TasksRemovedTasksResult"},
		{"tasks/list", "tasks-removed-tasks-list", "TasksRemovedTasksList"},
	} {
		params := map[string]any{}
		if item.method == "tasks/result" {
			params["taskId"] = "tasks-conformance-nonexistent-12345"
		}
		response, err := taskRequest(ctx, client, endpoint, item.method, params, 3801+i)
		if err == nil && rpcErrorCode(response.Body) != -32601 {
			err = fmt.Errorf("%s: expected -32601, got %d", item.method, rpcErrorCode(response.Body))
		}
		add(item.id, item.name, item.method+" is removed and returns -32601", err)
	}
	created, err := request("tools/call", map[string]any{"name": "failing_job", "arguments": map[string]any{}}, 3803)
	createdID, _ := created["taskId"].(string)
	if err == nil && (created["resultType"] != "task" || createdID == "") {
		err = fmt.Errorf("expected CreateTaskResult without task hint, got %v", created)
	}
	add("tasks-server-directed-creation-no-hint", "TasksServerDirectedCreationNoHint", "Task-supporting tool creates task without client hint", err)
	if createdID != "" {
		_, _ = taskWaitTerminal(ctx, client, endpoint, createdID)
	}
	legacy, err := request("tools/call", map[string]any{"name": "greet", "arguments": map[string]any{"name": "legacy-hint"}, "task": map[string]any{"ttl": 60000, "pollInterval": 100}}, 3804)
	content, _ := legacy["content"].([]any)
	if err == nil && (legacy["resultType"] == "task" || legacy["taskId"] != nil || len(content) == 0) {
		err = fmt.Errorf("legacy task hint changed sync result: %v", legacy)
	}
	add("sep-2663-legacy-task-param-ignored", "TasksLegacyTaskParamIgnored", "Legacy task hint is ignored on sync tool", err)
	instant, err := request("tools/call", map[string]any{"name": "slow_compute", "arguments": map[string]any{"seconds": 0, "label": "instant"}}, 3805)
	if err == nil {
		if instant["resultType"] == "task" {
			if instant["taskId"] == nil {
				err = fmt.Errorf("task shortcut missing taskId")
			}
		} else if _, ok := instant["content"].([]any); !ok {
			err = fmt.Errorf("sync shortcut missing content[]")
		}
	}
	add("tasks-immediate-result-shortcut", "TasksImmediateResultShortcut", "Fast tool may return task or sync result", err)
	var envelopeErrors []string
	sync, syncErr := request("tools/call", map[string]any{"name": "greet", "arguments": map[string]any{"name": "rt"}}, 3806)
	if syncErr != nil || sync["resultType"] != "complete" {
		envelopeErrors = append(envelopeErrors, fmt.Sprintf("sync tools/call: %v, resultType=%v", syncErr, sync["resultType"]))
	}
	getCreated, getErr := request("tools/call", map[string]any{"name": "slow_compute", "arguments": map[string]any{"seconds": 0, "label": "rt-get"}}, 3807)
	if getErr != nil {
		envelopeErrors = append(envelopeErrors, getErr.Error())
	} else if id, ok := getCreated["taskId"].(string); ok && id != "" {
		_, waitErr := taskWaitTerminal(ctx, client, endpoint, id)
		got, reqErr := request("tasks/get", map[string]any{"taskId": id}, 3808)
		if waitErr != nil || reqErr != nil || got["resultType"] != "complete" {
			envelopeErrors = append(envelopeErrors, fmt.Sprintf("tasks/get: wait=%v request=%v resultType=%v", waitErr, reqErr, got["resultType"]))
		}
	}
	long, longErr := request("tools/call", map[string]any{"name": "slow_compute", "arguments": map[string]any{"seconds": 60, "label": "rt-cancel"}}, 3809)
	if longErr != nil {
		envelopeErrors = append(envelopeErrors, longErr.Error())
	} else if id, ok := long["taskId"].(string); ok && id != "" {
		ack, ackErr := request("tasks/cancel", map[string]any{"taskId": id}, 3810)
		if ackErr != nil || ack["resultType"] != "complete" {
			envelopeErrors = append(envelopeErrors, fmt.Sprintf("tasks/cancel: %v, resultType=%v", ackErr, ack["resultType"]))
		}
	}
	elicit, elicitErr := request("tools/call", map[string]any{"name": "confirm_delete", "arguments": map[string]any{"filename": "rt.txt"}}, 3811)
	if elicitErr != nil {
		envelopeErrors = append(envelopeErrors, elicitErr.Error())
	} else if id, ok := elicit["taskId"].(string); ok && id != "" {
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			got, getErr := request("tasks/get", map[string]any{"taskId": id}, 3812)
			if getErr != nil || got["status"] == "input_required" {
				break
			}
			select {
			case <-ctx.Done():
				break
			case <-time.After(100 * time.Millisecond):
			}
		}
		ack, ackErr := request("tasks/update", map[string]any{"taskId": id, "inputResponses": map[string]any{"unknown-key": map[string]any{"ignored": true}}}, 3813)
		if ackErr != nil || ack["resultType"] != "complete" {
			envelopeErrors = append(envelopeErrors, fmt.Sprintf("tasks/update: %v, resultType=%v", ackErr, ack["resultType"]))
		}
		_, _ = request("tasks/cancel", map[string]any{"taskId": id}, 3814)
	}
	var envelopeErr error
	if len(envelopeErrors) > 0 {
		envelopeErr = fmt.Errorf("%s", strings.Join(envelopeErrors, "; "))
	}
	add("tasks-result-type-complete-on-non-task-responses", "TasksResultTypeCompleteOnNonTaskResponses", "Non-task responses use resultType complete", envelopeErr)
	durable, durableErr := request("tools/call", map[string]any{"name": "slow_compute", "arguments": map[string]any{"seconds": 60, "label": "consistency"}}, 3815)
	if durableErr == nil {
		id, _ := durable["taskId"].(string)
		if id == "" {
			durableErr = fmt.Errorf("slow_compute returned no taskId")
		} else {
			got, getErr := request("tasks/get", map[string]any{"taskId": id}, 3816)
			if getErr != nil || got["taskId"] != id {
				durableErr = fmt.Errorf("immediate tasks/get: %v, taskId=%v", getErr, got["taskId"])
			}
			_, _ = request("tasks/cancel", map[string]any{"taskId": id}, 3817)
		}
	}
	add("sep-2663-durable-create-strong-consistency", "TasksStrongConsistencyImmediateGet", "Task resolves immediately after creation", durableErr)
	unknown, unknownErr := taskRequest(ctx, client, endpoint, "tasks/get", map[string]any{"taskId": "tasks-conformance-nonexistent-12345"}, 3818)
	if unknownErr == nil && rpcErrorCode(unknown.Body) != -32602 {
		unknownErr = fmt.Errorf("expected -32602, got %d", rpcErrorCode(unknown.Body))
	}
	add("sep-2663-tasks-get-invalid-task-id-32602", "TasksGetUnknownTaskIdRejected", "Unknown taskId returns -32602", unknownErr)
	return checks
}
