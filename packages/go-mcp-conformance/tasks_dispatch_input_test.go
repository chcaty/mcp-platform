package mcpconformance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestTasksDispatchAndMRTRInput(t *testing.T) {
	var mu sync.Mutex
	next := 0
	type state struct {
		name      string
		inputs    map[string]any
		cancelled bool
	}
	tasks := map[string]*state{}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		defer request.Body.Close()
		var rpc struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		result := map[string]any{"resultType": "complete"}
		code := 0
		mu.Lock()
		switch rpc.Method {
		case "tasks/result", "tasks/list":
			code = -32601
		case "tools/call":
			name, _ := rpc.Params["name"].(string)
			if name == "greet" {
				result["content"] = []map[string]string{{"type": "text", "text": "hi"}}
			} else {
				next++
				id := fmt.Sprintf("task-%d", next)
				state := &state{name: name}
				if name == "confirm_delete" {
					state.inputs = map[string]any{"confirm": map[string]any{"method": "elicitation/create"}}
				}
				if name == "multi_input" {
					state.inputs = map[string]any{"a": map[string]any{"method": "elicitation/create"}, "b": map[string]any{"method": "elicitation/create"}}
				}
				tasks[id] = state
				result["resultType"], result["taskId"] = "task", id
			}
		case "tasks/get":
			id, _ := rpc.Params["taskId"].(string)
			state := tasks[id]
			if state == nil {
				code = -32602
			} else {
				result["taskId"] = id
				if state.cancelled {
					result["status"] = "cancelled"
				} else if len(state.inputs) > 0 {
					result["status"], result["inputRequests"] = "input_required", state.inputs
				} else {
					result["status"], result["result"] = "completed", map[string]any{"content": []map[string]string{{"type": "text", "text": "done"}}}
				}
			}
		case "tasks/update":
			id, _ := rpc.Params["taskId"].(string)
			if state := tasks[id]; state != nil {
				for key := range objectField(rpc.Params, "inputResponses") {
					delete(state.inputs, key)
				}
			}
		case "tasks/cancel":
			id, _ := rpc.Params["taskId"].(string)
			if state := tasks[id]; state != nil {
				state.cancelled = true
			}
		}
		mu.Unlock()
		body := map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result}
		if code != 0 {
			delete(body, "result")
			body["error"] = map[string]any{"code": code, "message": "rejected"}
		}
		writeJSON(writer, http.StatusOK, body)
	}))
	defer server.Close()
	for _, checks := range [][]Check{RunTasksDispatch(context.Background(), server.URL, nil), RunTasksMRTRInput(context.Background(), server.URL, nil)} {
		if len(checks) == 0 {
			t.Fatal("no checks")
		}
		for _, check := range checks {
			if check.Status != "SUCCESS" {
				t.Errorf("check = %+v", check)
			}
		}
	}
}
