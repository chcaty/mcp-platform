package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/resourcestore"
)

type blockingResourceStore struct {
	resourcestore.Store
	entered  chan struct{}
	release  chan struct{}
	canceled chan struct{}
	write    bool
}

func (s *blockingResourceStore) wait(ctx context.Context) error {
	close(s.entered)
	select {
	case <-ctx.Done():
		close(s.canceled)
		return ctx.Err()
	case <-s.release:
		return nil
	}
}

func (s *blockingResourceStore) Remember(ctx context.Context, entries []contracts.LearnedResourceEntry) error {
	if s.write {
		return s.wait(ctx)
	}
	return s.Store.Remember(ctx, entries)
}

func (s *blockingResourceStore) Targets(ctx context.Context, key string) ([]contracts.LearnedResourceOwner, error) {
	if !s.write {
		return nil, s.wait(ctx)
	}
	return s.Store.Targets(ctx, key)
}

func TestResourceBookkeepingObeysRequestCancellation(t *testing.T) {
	for _, tc := range []struct {
		name               string
		write, publication bool
	}{
		{name: "source lookup"},
		{name: "publication lookup", publication: true},
		{name: "tool resource-link write", write: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			downstream := newFakeDownstream(t)
			downstream.setToolResult("echo", map[string]any{"content": []any{map[string]any{"type": "resource_link", "uri": "file:///generated/report.csv"}}})
			h, _ := newHarness(t, downstream, allAccess)
			store := &blockingResourceStore{Store: resourcestore.NewMemory(), entered: make(chan struct{}), release: make(chan struct{}), canceled: make(chan struct{}), write: tc.write}
			h.learned = store
			if tc.publication {
				h.publication = &publicationRoute{id: "selected"}
			}
			method, params := "resources/read", `{"uri":"res://doc"}`
			if tc.write {
				method, params = "tools/call", `{"name":"echo"}`
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			req := httptest.NewRequest(http.MethodPost, "/mcp/srv-1", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`)).WithContext(ctx)
			done := make(chan struct{})
			go func() {
				defer close(done)
				h.ServeMCP(httptest.NewRecorder(), req, testUser(), "cancel-resource", "srv-1")
			}()
			defer func() { close(store.release); <-done }()
			select {
			case <-store.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("bookkeeping did not start")
			}
			cancel()
			select {
			case <-store.canceled:
			case <-time.After(time.Second):
				t.Fatal("bookkeeping retained an independent background context after HTTP cancellation")
			}
		})
	}
}
