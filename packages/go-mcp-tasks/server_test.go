package mcptasks

import (
	"context"
	"errors"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestServerMethodsWithOfficialSDKSession(t *testing.T) {
	ctx := context.Background()
	server := mcp.NewServer(&mcp.Implementation{Name: "tasks-test", Version: "1"}, nil)
	var updated, cancelled string
	if err := RegisterServerMethods(server, ServerHandlers{
		Get: func(_ context.Context, _ *mcp.ServerSession, params GetTaskParams) (GetTaskResult, error) {
			if params.TaskID != "task-1" {
				t.Errorf("tasks/get task ID = %q", params.TaskID)
			}
			if params.GetMeta()["vendor/trace"] != "trace-1" {
				t.Error("request metadata was lost", params.GetMeta())
			}
			result, err := NewGetTaskResult(Task{
				TaskID: params.TaskID, Status: StatusCompleted,
				CreatedAt: "2026-10-09T10:00:00Z", LastUpdatedAt: "2026-10-09T10:01:00Z",
			}, nil, map[string]any{"content": []any{}}, nil)
			result.SetMeta(map[string]any{"vendor/trace": "trace-1"})
			return result, err
		},
		Update: func(_ context.Context, _ *mcp.ServerSession, params UpdateTaskParams) (Ack, error) {
			updated = params.TaskID
			return NewAck(), nil
		},
		Cancel: func(_ context.Context, _ *mcp.ServerSession, params CancelTaskParams) (Ack, error) {
			cancelled = params.TaskID
			return NewAck(), nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "tasks-client", Version: "1"},
		&mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{Extensions: map[string]any{ExtensionID: ServerCapability()}}})
	if err := mcp.AddSendingCustomMethod[*getMethodParams, *getMethodResult](client, MethodGet); err != nil {
		t.Fatal(err)
	}
	if err := mcp.AddSendingCustomMethod[*updateMethodParams, *ackMethodResult](client, MethodUpdate); err != nil {
		t.Fatal(err)
	}
	if err := mcp.AddSendingCustomMethod[*cancelMethodParams, *ackMethodResult](client, MethodCancel); err != nil {
		t.Fatal(err)
	}
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })

	got, err := mcp.CallCustomMethod[*getMethodParams, *getMethodResult](ctx, clientSession, MethodGet,
		&getMethodParams{GetTaskParams: GetTaskParams{TaskID: "task-1", ParamsBase: mcp.ParamsBase{Meta: mcp.Meta{"vendor/trace": "trace-1"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusCompleted || got.Result == nil || got.TaskID != "task-1" {
		t.Fatalf("tasks/get result = %+v", got)
	}
	if got.GetMeta()["vendor/trace"] != "trace-1" {
		t.Fatal("response metadata was lost", got.GetMeta())
	}
	ack, err := mcp.CallCustomMethod[*updateMethodParams, *ackMethodResult](ctx, clientSession, MethodUpdate,
		&updateMethodParams{UpdateTaskParams: UpdateTaskParams{TaskID: "task-1", InputResponses: map[string]any{}}})
	if err != nil || ack.ResultType != "complete" || updated != "task-1" {
		t.Fatalf("tasks/update = %+v, %v, task ID %q", ack, err, updated)
	}
	ack, err = mcp.CallCustomMethod[*cancelMethodParams, *ackMethodResult](ctx, clientSession, MethodCancel,
		&cancelMethodParams{CancelTaskParams: CancelTaskParams{TaskID: "task-1"}})
	if err != nil || ack.ResultType != "complete" || cancelled != "task-1" {
		t.Fatalf("tasks/cancel = %+v, %v, task ID %q", ack, err, cancelled)
	}
	_, err = mcp.CallCustomMethod[*updateMethodParams, *ackMethodResult](ctx, clientSession, MethodUpdate,
		&updateMethodParams{UpdateTaskParams: UpdateTaskParams{TaskID: "task-1"}})
	var rpcErr *jsonrpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeInvalidParams {
		t.Fatalf("missing inputResponses error = %v, want invalid params", err)
	}
}

func TestRegisterServerMethodsRejectsMissingHandler(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "tasks-test", Version: "1"}, nil)
	if err := RegisterServerMethods(server, ServerHandlers{}); err == nil {
		t.Fatal("incomplete Tasks server was registered")
	}
}

func TestServerRejectsMissingRequestCapability(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "tasks-capability", Version: "1"}, nil)
	called := false
	if err := RegisterServerMethods(server, ServerHandlers{
		Get: func(context.Context, *mcp.ServerSession, GetTaskParams) (GetTaskResult, error) {
			called = true
			return GetTaskResult{}, nil
		},
		Update: func(context.Context, *mcp.ServerSession, UpdateTaskParams) (Ack, error) {
			called = true
			return NewAck(), nil
		},
		Cancel: func(context.Context, *mcp.ServerSession, CancelTaskParams) (Ack, error) {
			called = true
			return NewAck(), nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "no-tasks-capability", Version: "1"}, nil)
	if err := mcp.AddSendingCustomMethod[*GetTaskParams, *GetTaskResult](client, MethodGet); err != nil {
		t.Fatal(err)
	}
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	clientSession, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })
	_, err = mcp.CallCustomMethod[*GetTaskParams, *GetTaskResult](t.Context(), clientSession, MethodGet, &GetTaskParams{TaskID: "task"})
	var rpcErr *jsonrpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != MissingCapabilityCode || called {
		t.Fatalf("missing capability: handler called=%v, error=%v", called, err)
	}
}
