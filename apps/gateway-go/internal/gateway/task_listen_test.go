package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/routing"
	"github.com/mcp-platform/mcptasks"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

type taskListenRecorder struct {
	*httptest.ResponseRecorder
	flushed chan struct{}
	once    sync.Once
}

func (w *taskListenRecorder) Flush() {
	w.ResponseRecorder.Flush()
	w.once.Do(func() { close(w.flushed) })
}

func taskListenRequest(t *testing.T, taskIDs []string, capable bool) (*http.Request, *jsonrpc.Request) {
	t.Helper()
	params := map[string]any{
		"notifications": map[string]any{"taskIds": taskIDs},
		"_meta":         map[string]any{"io.modelcontextprotocol/protocolVersion": mcptasks.SpecVersion},
	}
	if capable {
		params = mcptasks.WithCapability(params)
	}
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": "listen-1", "method": "subscriptions/listen", "params": params,
	})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := jsonrpc.DecodeMessage(body)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(string(body)))
	request.Header.Set("Mcp-Protocol-Version", mcptasks.SpecVersion)
	request.Header.Set("Mcp-Method", "subscriptions/listen")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	return request, decoded.(*jsonrpc.Request)
}

func taskListenFrames(t *testing.T, body string) []map[string]any {
	t.Helper()
	frames := []map[string]any{}
	for _, block := range strings.Split(body, "\n\n") {
		for _, line := range strings.Split(block, "\n") {
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var frame map[string]any
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &frame); err != nil {
				t.Fatal(err)
			}
			frames = append(frames, frame)
		}
	}
	return frames
}

func TestTaskListenAcknowledgesThenPushesCompleteSnapshot(t *testing.T) {
	var observed atomic.Int32
	h := &Handler{tasks: TaskOptions{
		Tokens: routing.NewTokenCodec([]string{"key"}),
		OnListenRead: func(failed bool) {
			if failed {
				t.Error("successful task read reported as failed")
			}
			observed.Add(1)
		},
	}}
	var reads atomic.Int32
	h.taskHandler = func(_ context.Context, _ []byte, _ *contracts.UserContext, _ string) []byte {
		status := "working"
		payload := ""
		switch reads.Add(1) {
		case 2:
			status = "input_required"
			payload = `,"inputRequests":{"question":{"method":"elicitation/create","params":{"mode":"form","message":"Continue?","requestedSchema":{"type":"object","properties":{}}}}}`
		case 3:
			status = "completed"
			payload = `,"result":{"content":[{"type":"text","text":"done"}]}`
		}
		return []byte(`{"jsonrpc":"2.0","id":"task-listen-check","result":{"resultType":"complete","taskId":"signed-task","status":"` + status + `","createdAt":"2026-10-11T00:00:00Z","lastUpdatedAt":"2026-10-11T00:00:01Z","ttlMs":60000` + payload + `}}`)
	}
	request, rpc := taskListenRequest(t, []string{"signed-task"}, true)
	ctx, cancel := context.WithTimeout(request.Context(), 20*time.Second)
	defer cancel()
	request = request.WithContext(ctx)
	response := httptest.NewRecorder()
	if !h.serveTaskListen(response, request, &contracts.UserContext{}, "req-1", "", rpc) {
		t.Fatal("task subscription was not intercepted")
	}
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("response = %d %s", response.Code, response.Body.String())
	}
	frames := taskListenFrames(t, response.Body.String())
	if len(frames) != 5 || frames[0]["method"] != "notifications/subscriptions/acknowledged" ||
		frames[1]["method"] != mcptasks.NotificationMethod || frames[2]["method"] != mcptasks.NotificationMethod ||
		frames[3]["method"] != mcptasks.NotificationMethod || frames[4]["result"] == nil {
		t.Fatalf("unexpected frames after %d task reads: %#v", reads.Load(), frames)
	}
	ack := frames[0]["params"].(map[string]any)
	if ack["notifications"].(map[string]any)["taskIds"].([]any)[0] != "signed-task" {
		t.Fatalf("wrong acknowledged task: %#v", ack)
	}
	for _, frame := range frames[1:4] {
		params := frame["params"].(map[string]any)
		if params["taskId"] != "signed-task" || params["resultType"] != nil ||
			params["_meta"].(map[string]any)[subscriptionIDMetaKey] != "listen-1" {
			t.Fatalf("invalid task notification: %#v", frame)
		}
	}
	if frames[2]["params"].(map[string]any)["status"] != "input_required" ||
		frames[2]["params"].(map[string]any)["inputRequests"] == nil {
		t.Fatalf("input request missing: %#v", frames[2])
	}
	if frames[3]["params"].(map[string]any)["status"] != "completed" ||
		frames[3]["params"].(map[string]any)["result"] == nil {
		t.Fatalf("terminal result missing: %#v", frames[3])
	}
	if observed.Load() != reads.Load() {
		t.Fatalf("observed %d of %d task reads", observed.Load(), reads.Load())
	}
}

func TestTaskListenRejectsMissingCapabilityBeforeAcknowledgement(t *testing.T) {
	h := &Handler{tasks: TaskOptions{Tokens: routing.NewTokenCodec([]string{"key"})}}
	var reads atomic.Int32
	h.taskHandler = func(context.Context, []byte, *contracts.UserContext, string) []byte {
		reads.Add(1)
		return nil
	}
	request, rpc := taskListenRequest(t, []string{"some-task"}, false)
	response := httptest.NewRecorder()
	h.serveTaskListen(response, request, &contracts.UserContext{}, "req-1", "", rpc)
	if reads.Load() != 0 || strings.Contains(response.Body.String(), "subscriptions/acknowledged") {
		t.Fatalf("unauthorized listen reached task reader: %s", response.Body.String())
	}
	var envelope struct {
		Error struct {
			Code int            `json:"code"`
			Data map[string]any `json:"data"`
		} `json:"error"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Error.Code != mcptasks.MissingCapabilityCode || envelope.Error.Data["requiredCapabilities"] == nil {
		t.Fatalf("missing capability error: %s", response.Body.String())
	}
}

func TestTaskListenRejectsForeignTaskBeforeAcknowledgement(t *testing.T) {
	h := &Handler{tasks: TaskOptions{Tokens: routing.NewTokenCodec([]string{"key"})}}
	h.taskHandler = func(_ context.Context, body []byte, _ *contracts.UserContext, _ string) []byte {
		if strings.Contains(string(body), "foreign-task") {
			return []byte(`{"jsonrpc":"2.0","id":"task-listen-check","error":{"code":-32602,"message":"Task not found"}}`)
		}
		return []byte(`{"jsonrpc":"2.0","id":"task-listen-check","result":{"resultType":"complete","taskId":"owned-task","status":"working","createdAt":"2026-10-11T00:00:00Z","lastUpdatedAt":"2026-10-11T00:00:00Z","ttlMs":60000}}`)
	}
	request, rpc := taskListenRequest(t, []string{"owned-task", "foreign-task"}, true)
	response := httptest.NewRecorder()
	h.serveTaskListen(response, request, &contracts.UserContext{}, "req-1", "", rpc)
	if strings.Contains(response.Body.String(), "owned-task") || strings.Contains(response.Body.String(), "subscriptions/acknowledged") {
		t.Fatalf("partial subscription disclosed task: %s", response.Body.String())
	}
}

func TestTaskListenReleasesStreamOnDisconnectOrShutdown(t *testing.T) {
	for _, name := range []string{"disconnect", "shutdown", "policy-change"} {
		t.Run(name, func(t *testing.T) {
			stop := make(chan struct{})
			policyStop := make(chan struct{})
			var active atomic.Int32
			h := &Handler{tasks: TaskOptions{
				Tokens: routing.NewTokenCodec([]string{"key"}), ListenStop: stop, PolicyStop: policyStop,
				AcquireListen: func() (func(), bool) {
					active.Add(1)
					return func() { active.Add(-1) }, true
				},
			}}
			h.taskHandler = func(context.Context, []byte, *contracts.UserContext, string) []byte {
				return []byte(`{"jsonrpc":"2.0","id":"task-listen-check","result":{"resultType":"complete","taskId":"task","status":"working","createdAt":"2026-10-11T00:00:00Z","lastUpdatedAt":"2026-10-11T00:00:00Z","ttlMs":60000}}`)
			}
			request, rpc := taskListenRequest(t, []string{"task"}, true)
			ctx, cancel := context.WithCancel(request.Context())
			defer cancel()
			request = request.WithContext(ctx)
			writer := &taskListenRecorder{ResponseRecorder: httptest.NewRecorder(), flushed: make(chan struct{})}
			done := make(chan struct{})
			go func() {
				defer close(done)
				h.serveTaskListen(writer, request, &contracts.UserContext{}, "req-1", "", rpc)
			}()
			select {
			case <-writer.flushed:
			case <-time.After(time.Second):
				t.Fatal("subscription did not acknowledge")
			}
			switch name {
			case "shutdown":
				close(stop)
			case "policy-change":
				close(policyStop)
			default:
				cancel()
			}
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("subscription did not stop")
			}
			if active.Load() != 0 {
				t.Fatal("subscription slot was not released")
			}
			frames := taskListenFrames(t, writer.Body.String())
			if name != "disconnect" && (len(frames) != 3 || frames[2]["result"] == nil) {
				t.Fatalf("stream close was not graceful: %#v", frames)
			}
		})
	}
}
