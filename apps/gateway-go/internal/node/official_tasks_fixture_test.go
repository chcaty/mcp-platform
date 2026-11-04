package node

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/mcptasks"
)

// These downstream tools supply the fixtures required by the upstream Tasks
// scenarios. The official client always calls the real Gateway HTTP handler;
// task routing, capability checks, envelopes and IDs remain production code.
type officialTaskFixture struct {
	mu    sync.Mutex
	tasks map[string]*officialFixtureTask
	next  int
}

type officialFixtureTask struct {
	created time.Time
	ready   time.Time
	status  string
	result  map[string]any
	failure map[string]any
	inputs  map[string]any
}

func newOfficialTaskGateway(t *testing.T, n *Node, reportDir string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	var requests []map[string]any
	handler := n.handler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		mu.Lock()
		requests = append(requests, map[string]any{"method": r.Method, "path": r.URL.Path, "headers": r.Header.Clone(), "body": json.RawMessage(body)})
		mu.Unlock()
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		server.Close()
		mu.Lock()
		defer mu.Unlock()
		data, err := json.MarshalIndent(requests, "", "  ")
		if err == nil {
			err = os.WriteFile(filepath.Join(reportDir, "requests.json"), data, 0o600)
		}
		if err != nil {
			t.Error(err)
		}
	})
	return server
}

func newOfficialTaskDownstream(t *testing.T) *fakeDownstream {
	t.Helper()
	peer := newFakeDownstream(t)
	peer.setHandshake(mcptasks.SpecVersion, tasksInitializeCapabilities())
	peer.tools = nil
	for _, name := range []string{"greet", "slow_compute", "failing_job", "protocol_error_job", "confirm_delete", "multi_input", "test_tool_with_task"} {
		support := "optional"
		if name == "greet" {
			support = "forbidden"
		} else if name == "failing_job" || name == "test_tool_with_task" {
			support = "required"
		}
		peer.tools = append(peer.tools, map[string]any{
			"name": name, "description": "Official Tasks conformance fixture: " + name,
			"inputSchema": map[string]any{"type": "object"},
			"execution":   map[string]any{"taskSupport": support},
		})
	}
	fixture := &officialTaskFixture{tasks: make(map[string]*officialFixtureTask)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var rpc struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := json.Unmarshal(body, &rpc); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if rpc.Method != "tools/call" && !strings.HasPrefix(rpc.Method, "tasks/") {
			r.Body = io.NopCloser(bytes.NewReader(body))
			peer.handle(w, r)
			return
		}
		result, rpcError := fixture.request(rpc.Method, rpc.Params)
		response := map[string]any{"jsonrpc": "2.0", "id": rpc.ID}
		if rpcError != nil {
			response["error"] = rpcError
		} else {
			response["result"] = result
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(response); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	peer.srv = server
	return peer
}

func (f *officialTaskFixture) request(method string, params map[string]any) (map[string]any, map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if method == "tools/call" {
		return f.call(params)
	}
	id, _ := params["taskId"].(string)
	task := f.tasks[id]
	if task == nil {
		return nil, map[string]any{"code": -32602, "message": "Unknown fixture task"}
	}
	f.finish(task)
	switch method {
	case mcptasks.MethodGet:
		result := fixtureTaskEnvelope(id, task, "complete")
		if task.status == "input_required" {
			result["inputRequests"] = task.inputs
		} else if task.status == "completed" {
			result["result"] = task.result
		} else if task.status == "failed" {
			result["error"] = task.failure
		}
		return result, nil
	case mcptasks.MethodUpdate:
		responses, _ := params["inputResponses"].(map[string]any)
		for key, response := range responses {
			if _, exists := task.inputs[key]; exists {
				delete(task.inputs, key)
				task.result = fixtureToolResult(fmt.Sprint(response))
			}
		}
		if task.status == "input_required" && len(task.inputs) == 0 {
			task.status = "completed"
		}
		return map[string]any{"resultType": "complete"}, nil
	case mcptasks.MethodCancel:
		if task.status == "working" || task.status == "input_required" {
			task.status = "cancelled"
		}
		return map[string]any{"resultType": "complete"}, nil
	default:
		return nil, map[string]any{"code": -32601, "message": "Method not found"}
	}
}

func (f *officialTaskFixture) call(params map[string]any) (map[string]any, map[string]any) {
	name, _ := params["name"].(string)
	args, _ := params["arguments"].(map[string]any)
	if name == "greet" {
		return fixtureToolResult(fmt.Sprintf("Hello, %v!", args["name"])), nil
	}
	if !mcptasks.HasClientCapability(params) {
		if name == "failing_job" || name == "test_tool_with_task" {
			return nil, map[string]any{"code": mcptasks.MissingCapabilityCode, "message": "Tasks capability required", "data": mcptasks.MissingCapabilityErrorData()}
		}
		return fixtureToolResult("Synchronous computation"), nil
	}
	if name == "test_tool_with_task" {
		responses, _ := params["inputResponses"].(map[string]any)
		if responses["user_name"] == nil {
			return map[string]any{"resultType": "input_required", "inputRequests": map[string]any{"user_name": fixtureInputRequest()}}, nil
		}
	}
	now := time.Now().UTC()
	task := &officialFixtureTask{created: now, status: "working", result: fixtureToolResult("Computation complete")}
	switch name {
	case "slow_compute":
		seconds, _ := args["seconds"].(float64)
		task.ready = now.Add(time.Duration(seconds * float64(time.Second)))
	case "failing_job":
		task.ready = now.Add(time.Second)
		task.result = fixtureToolResult("Tool execution failed")
		task.result["isError"] = true
	case "protocol_error_job":
		task.ready = now.Add(time.Second)
		task.failure = map[string]any{"code": -32603, "message": "Fixture protocol failure"}
	case "confirm_delete", "multi_input":
		task.status = "input_required"
		task.inputs = map[string]any{"approval": fixtureInputRequest()}
		if name == "multi_input" {
			task.inputs["second_approval"] = fixtureInputRequest()
		}
	case "test_tool_with_task":
		task.ready = now
		task.result = fixtureToolResult(fmt.Sprint(params["inputResponses"]))
	default:
		return nil, map[string]any{"code": -32602, "message": "Unknown fixture tool"}
	}
	f.next++
	id := fmt.Sprintf("official-task-%d", f.next)
	f.tasks[id] = task
	return fixtureTaskEnvelope(id, task, "task"), nil
}

func (f *officialTaskFixture) finish(task *officialFixtureTask) {
	if task.status == "working" && !task.ready.IsZero() && !time.Now().Before(task.ready) {
		task.status = "completed"
		if task.failure != nil {
			task.status = "failed"
		}
	}
}

func fixtureTaskEnvelope(id string, task *officialFixtureTask, resultType string) map[string]any {
	return map[string]any{
		"resultType": resultType, "taskId": id, "status": task.status,
		"createdAt": task.created.Format(time.RFC3339Nano), "lastUpdatedAt": time.Now().UTC().Format(time.RFC3339Nano),
		"ttlMs": 3600000, "pollIntervalMs": 100,
	}
}

func fixtureToolResult(text string) map[string]any {
	return map[string]any{"resultType": "complete", "content": []map[string]any{{"type": "text", "text": text}}}
}

func fixtureInputRequest() map[string]any {
	return map[string]any{"method": "elicitation/create", "params": map[string]any{
		"message": "Confirm fixture operation", "requestedSchema": map[string]any{
			"type": "object", "properties": map[string]any{"confirm": map[string]any{"type": "boolean"}, "name": map[string]any{"type": "string"}},
		},
	}}
}
