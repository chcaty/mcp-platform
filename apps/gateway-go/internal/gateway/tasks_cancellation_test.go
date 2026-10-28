package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/taskstore"
	"github.com/mcp-platform/mcptasks"
)

type pendingTaskWrite struct {
	taskstore.Store
	entered chan context.Context
	release chan struct{}
	written chan error
}

func (s *pendingTaskWrite) Set(ctx context.Context, record *contracts.TaskRecord) error {
	s.entered <- ctx
	var err error
	select {
	case <-ctx.Done():
		err = ctx.Err()
	case <-s.release:
		err = s.Store.Set(ctx, record)
	}
	s.written <- err
	return err
}

func TestCreatedTaskOwnershipSurvivesCallerCancellation(t *testing.T) {
	h, store := newV1OwnershipHarness(t)
	pending := &pendingTaskWrite{Store: store, entered: make(chan context.Context, 1), release: make(chan struct{}), written: make(chan error, 1)}
	h.tasks.Store = pending
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	req := httptest.NewRequest(http.MethodPost, "/mcp/srv", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create","task":{}}}`)).WithContext(ctx)
	req.Header.Set("Mcp-Protocol-Version", mcptasks.ProtocolVersionV1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeMCP(httptest.NewRecorder(), req, testUser(), "canceled-create", "srv")
	}()
	defer func() { close(pending.release); <-done }()
	var recordCtx context.Context
	select {
	case recordCtx = <-pending.entered:
	case <-time.After(time.Second):
		t.Fatal("created downstream task did not reach ownership registration")
	}
	cancel()
	if err := recordCtx.Err(); err != nil {
		t.Fatalf("created task lost ownership registration on caller cancellation: %v", err)
	}
	deadline, ok := recordCtx.Deadline()
	if !ok || time.Until(deadline) > 5*time.Second {
		t.Fatal("ownership registration has no bounded five-second budget")
	}
	requestDeadline, _ := ctx.Deadline()
	if !deadline.After(requestDeadline) {
		t.Fatal("already-created task ownership registration inherited the caller's shorter deadline")
	}
	// The original call is still waiting for its bounded ownership write.
	select {
	case <-done:
		t.Fatal("call returned before ownership registration completed")
	default:
	}
	pending.release <- struct{}{}
	select {
	case err := <-pending.written:
		if err != nil {
			t.Fatalf("ownership write failed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("ownership write did not complete")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("canceled request did not finish")
	}
	listed := serveV1Owner(t, h, testUser(), mcptasks.MethodListV1, map[string]any{})["tasks"].([]any)
	if len(listed) != 1 {
		t.Fatalf("caller could not recover its previously created task: %+v", listed)
	}
}

type pendingTaskRead struct {
	taskstore.Store
	entered  chan struct{}
	release  chan struct{}
	canceled chan struct{}
}

func (s *pendingTaskRead) Get(ctx context.Context, taskID, sourceServerID string) (*contracts.TaskRecord, error) {
	close(s.entered)
	select {
	case <-ctx.Done():
		close(s.canceled)
		return nil, ctx.Err()
	case <-s.release:
		return nil, nil
	}
}

func TestV1TaskListOwnershipLookupObeysCallerCancellation(t *testing.T) {
	h, store := newV1OwnershipHarness(t)
	pending := &pendingTaskRead{Store: store, entered: make(chan struct{}), release: make(chan struct{}), canceled: make(chan struct{})}
	h.tasks.Store = pending
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := httptest.NewRequest(http.MethodPost, "/mcp/srv", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tasks/list","params":{}}`)).WithContext(ctx)
	req.Header.Set("Mcp-Protocol-Version", mcptasks.ProtocolVersionV1)
	done := make(chan struct{})
	go func() { defer close(done); h.ServeMCP(httptest.NewRecorder(), req, testUser(), "canceled-list", "srv") }()
	defer func() { close(pending.release); <-done }()
	select {
	case <-pending.entered:
	case <-time.After(time.Second):
		t.Fatal("ownership lookup did not start")
	}
	cancel()
	select {
	case <-pending.canceled:
	case <-time.After(time.Second):
		t.Fatal("ownership lookup ignored caller cancellation")
	}
}
