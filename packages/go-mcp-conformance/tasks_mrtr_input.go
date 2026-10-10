package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

func taskWaitInputs(ctx context.Context, client *http.Client, endpoint, taskID string, count int) (map[string]any, error) {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		response, err := taskRequest(ctx, client, endpoint, "tasks/get", map[string]any{"taskId": taskID}, 3901)
		if err != nil {
			return nil, err
		}
		if code := rpcErrorCode(response.Body); code != 0 {
			return nil, fmt.Errorf("tasks/get returned %d", code)
		}
		result := objectField(response.Body, "result")
		if result["status"] == "input_required" && len(objectField(result, "inputRequests")) >= count {
			return result, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return nil, fmt.Errorf("task %s did not surface %d input requests", taskID, count)
}

func taskUpdate(ctx context.Context, client *http.Client, endpoint, taskID string, answers map[string]any) (map[string]any, error) {
	response, err := taskRequest(ctx, client, endpoint, "tasks/update", map[string]any{"taskId": taskID, "inputResponses": answers}, 3902)
	if err != nil {
		return nil, err
	}
	if code := rpcErrorCode(response.Body); code != 0 {
		return nil, fmt.Errorf("tasks/update returned %d", code)
	}
	return objectField(response.Body, "result"), nil
}

// RunTasksMRTRInput ports the Tasks input-required, resume and partial-fulfillment fixture.
func RunTasksMRTRInput(ctx context.Context, endpoint string, client *http.Client) []Check {
	checks := make([]Check, 0, 3)
	makeCheck := func(id, name, description string, err error) {
		check := newCheck(id, name, description, nil)
		if err != nil {
			check.Status, check.ErrorMessage = "FAILURE", err.Error()
		}
		checks = append(checks, check)
	}
	create := func(name string, args map[string]any) (string, error) {
		result, err := taskCreate(ctx, client, endpoint, name, args, 3903)
		if err != nil {
			return "", err
		}
		id, _ := result["taskId"].(string)
		if id == "" {
			return "", fmt.Errorf("%s did not create a task", name)
		}
		return id, nil
	}
	firstID, err := create("confirm_delete", map[string]any{"filename": "mrtr-input.txt"})
	if err == nil {
		var task map[string]any
		task, err = taskWaitInputs(ctx, client, endpoint, firstID, 1)
		if err == nil {
			for _, value := range objectField(task, "inputRequests") {
				request, ok := value.(map[string]any)
				if !ok || request["method"] == nil {
					err = fmt.Errorf("inputRequest lacks method")
				}
				break
			}
		}
		_, _ = taskCancel(ctx, client, endpoint, firstID, 3904)
	}
	makeCheck("sep-2663-tasks-get-status-input-required", "TasksMRTRInputRequestsOnTasksGet", "Input-required task surfaces inputRequests with method", err)
	resumeID, err := create("confirm_delete", map[string]any{"filename": "mrtr-resume.txt"})
	if err == nil {
		var task map[string]any
		task, err = taskWaitInputs(ctx, client, endpoint, resumeID, 1)
		if err == nil {
			answers := map[string]any{}
			for key := range objectField(task, "inputRequests") {
				answers[key] = map[string]any{"action": "accept", "content": map[string]any{"confirm": true}}
			}
			var ack map[string]any
			ack, err = taskUpdate(ctx, client, endpoint, resumeID, answers)
			if err == nil {
				if !taskCancelAckValid(ack) {
					err = fmt.Errorf("tasks/update ack has invalid envelope: %v", ack)
				} else {
					var terminal map[string]any
					terminal, err = taskWaitTerminal(ctx, client, endpoint, resumeID)
					if err == nil && terminal["status"] != "completed" {
						err = fmt.Errorf("resumed task status is %v", terminal["status"])
					}
				}
			}
		}
	}
	makeCheck("tasks-mrtr-tasks-update-resumes", "TasksMRTRTasksUpdateResumes", "tasks/update acknowledges input and resumes task", err)
	multiID, err := create("multi_input", map[string]any{})
	if err == nil {
		var task map[string]any
		task, err = taskWaitInputs(ctx, client, endpoint, multiID, 2)
		if err == nil {
			keys := make([]string, 0, len(objectField(task, "inputRequests")))
			for key := range objectField(task, "inputRequests") {
				keys = append(keys, key)
			}
			first, second := keys[0], keys[1]
			answer := func(name string) map[string]any {
				return map[string]any{"action": "accept", "content": map[string]any{"name": name, "confirm": true}}
			}
			var ack map[string]any
			ack, err = taskUpdate(ctx, client, endpoint, multiID, map[string]any{first: answer("partial-1")})
			if err == nil && ack["resultType"] != "complete" {
				err = fmt.Errorf("partial update missing resultType complete")
			}
			if err == nil {
				response, getErr := taskRequest(ctx, client, endpoint, "tasks/get", map[string]any{"taskId": multiID}, 3905)
				after := objectField(response.Body, "result")
				remaining := objectField(after, "inputRequests")
				if getErr != nil || after["status"] != "input_required" || remaining[second] == nil || remaining[first] != nil {
					err = fmt.Errorf("partial fulfillment did not retain only unanswered input: %v", after)
				}
			}
			if err == nil {
				_, err = taskUpdate(ctx, client, endpoint, multiID, map[string]any{second: answer("partial-2")})
			}
			if err == nil {
				terminal, waitErr := taskWaitTerminal(ctx, client, endpoint, multiID)
				err = waitErr
				if err == nil && terminal["status"] != "completed" {
					err = fmt.Errorf("fully answered task status is %v", terminal["status"])
				}
			}
		}
	}
	makeCheck("tasks-mrtr-partial-fulfillment", "TasksMRTRPartialFulfillment", "Partial update keeps unanswered request pending", err)
	return checks
}
