package mcptasks

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestLegacyServerMethodsWithOfficialSDKSession(t *testing.T) {
	ctx := t.Context()
	server := mcp.NewServer(&mcp.Implementation{Name: "tasks-v1", Version: "1"},
		&mcp.ServerOptions{SupportedProtocolVersions: []string{ProtocolVersionV1}})
	task := TaskV1{TaskID: "legacy", Status: StatusCompleted, CreatedAt: "", LastUpdatedAt: ""}
	if err := RegisterServerMethodsV1(server, ServerHandlersV1{
		Get: func(ctx context.Context, _ *mcp.ServerSession, params GetTaskParams) (GetTaskResultV1, error) {
			if ctx == nil || params.TaskID != task.TaskID || params.GetMeta()["vendor/trace"] != "trace" {
				t.Errorf("lost request context or metadata: %+v", params)
			}
			return GetTaskResultV1{TaskV1: task}, nil
		},
		Result: func(context.Context, *mcp.ServerSession, GetTaskParams) (TaskResultV1, error) {
			return TaskResultV1{ResultBase: mcp.ResultBase{Meta: mcp.Meta{"vendor/trace": "trace"}},
				Fields: map[string]any{"answer": "original operation result"}}, nil
		},
		List: func(_ context.Context, _ *mcp.ServerSession, params ListTasksParamsV1) (ListTasksResultV1, error) {
			if params.Cursor == nil {
				return ListTasksResultV1{Tasks: []TaskV1{task}, NextCursor: "next"}, nil
			}
			if *params.Cursor != "next" {
				t.Errorf("cursor = %q", *params.Cursor)
			}
			return ListTasksResultV1{Tasks: []TaskV1{}}, nil
		},
		Cancel: func(context.Context, *mcp.ServerSession, CancelTaskParams) (CancelTaskResultV1, error) {
			cancelled := task
			cancelled.Status = StatusCancelled
			return CancelTaskResultV1{TaskV1: cancelled}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "tasks-v1-client", Version: "1"}, nil)
	if err := mcp.AddSendingCustomMethod[*GetTaskParams, *GetTaskResultV1](client, MethodGet); err != nil {
		t.Fatal(err)
	}
	if err := mcp.AddSendingCustomMethod[*GetTaskParams, *TaskResultV1](client, MethodResultV1); err != nil {
		t.Fatal(err)
	}
	if err := mcp.AddSendingCustomMethod[*ListTasksParamsV1, *ListTasksResultV1](client, MethodListV1); err != nil {
		t.Fatal(err)
	}
	if err := mcp.AddSendingCustomMethod[*CancelTaskParams, *CancelTaskResultV1](client, MethodCancel); err != nil {
		t.Fatal(err)
	}
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })
	params := &GetTaskParams{TaskID: task.TaskID, ParamsBase: mcp.ParamsBase{Meta: mcp.Meta{"vendor/trace": "trace"}}}
	got, err := mcp.CallCustomMethod[*GetTaskParams, *GetTaskResultV1](ctx, clientSession, MethodGet, params)
	if err != nil || got == nil || got.TaskID != task.TaskID || got.TTL != nil {
		t.Fatalf("get = %+v, %v", got, err)
	}
	result, err := mcp.CallCustomMethod[*GetTaskParams, *TaskResultV1](ctx, clientSession, MethodResultV1, params)
	if err != nil || result == nil || result.Fields["answer"] != "original operation result" || result.GetMeta()["vendor/trace"] != "trace" {
		t.Fatalf("result = %+v, %v", result, err)
	}
	page, err := mcp.CallCustomMethod[*ListTasksParamsV1, *ListTasksResultV1](ctx, clientSession, MethodListV1, nil)
	if err != nil || page == nil || len(page.Tasks) != 1 || page.NextCursor != "next" {
		t.Fatalf("list = %+v, %v", page, err)
	}
	page, err = mcp.CallCustomMethod[*ListTasksParamsV1, *ListTasksResultV1](ctx, clientSession, MethodListV1, &ListTasksParamsV1{Cursor: &page.NextCursor})
	if err != nil || page == nil || page.Tasks == nil || len(page.Tasks) != 0 {
		t.Fatalf("next page = %+v, %v", page, err)
	}
	cancelled, err := mcp.CallCustomMethod[*CancelTaskParams, *CancelTaskResultV1](ctx, clientSession, MethodCancel, &CancelTaskParams{TaskID: task.TaskID})
	if err != nil || cancelled == nil || cancelled.Status != StatusCancelled {
		t.Fatalf("cancel = %+v, %v", cancelled, err)
	}
}
