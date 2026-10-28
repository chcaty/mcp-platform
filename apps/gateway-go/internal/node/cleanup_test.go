package node

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/gateway/internal/resourcestore"
	"github.com/mcp-platform/gateway/internal/taskstore"
)

func TestCloseBoundsDependencyWaitAndJoinsCleanup(t *testing.T) {
	n := newTestNode(t, nil)
	resources := &blockingCloseResources{
		Store: n.learned, entered: make(chan struct{}), release: make(chan struct{}),
	}
	n.learned = resources
	tasks := &closeCountingTasks{Store: n.tasks}
	n.tasks = tasks
	var release sync.Once
	unblock := func() { release.Do(func() { close(resources.release) }) }
	defer unblock()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- n.Close(ctx) }()
	select {
	case <-resources.entered:
	case <-time.After(time.Second):
		t.Fatal("shared resource cleanup did not start")
	}
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled Close = %v, want context canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close ignored cancellation while a shared dependency was closing")
	}

	ctx, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	if err := n.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("retry while cleanup is blocked = %v, want deadline", err)
	}
	if got := resources.closes.Load(); got != 1 {
		t.Fatalf("shared resource cleanup started %d times, want once", got)
	}
	if got := tasks.closes.Load(); got != 0 {
		t.Fatalf("task store closed before resource cleanup finished: %d", got)
	}

	unblock()
	ctx, finish := context.WithTimeout(context.Background(), time.Second)
	defer finish()
	if err := n.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := n.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if got := resources.closes.Load(); got != 1 {
		t.Fatalf("shared resource cleanup finished %d times, want once", got)
	}
	if got := tasks.closes.Load(); got != 1 {
		t.Fatalf("task store closed %d times, want once", got)
	}
}

func TestCloseRetainsStoresUntilRootRegistryFinishes(t *testing.T) {
	n := newTestNode(t, nil)
	resources := &closeTrackingResources{Store: n.learned}
	n.learned = resources
	tasks := &closeCountingTasks{Store: n.tasks}
	n.tasks = tasks
	downstream := newFakeDownstream(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	defer func() { unblock.Do(func() { close(release) }) }()
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			close(entered)
			<-release
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Mcp-Session-Id", "root-session")
		downstream.handle(w, r)
	}))
	t.Cleanup(endpoint.Close)
	if err := n.reg.Reload(context.Background(), "server", registry.RouteConfig{
		Enabled: true, URL: endpoint.URL,
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- n.Close(ctx) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("root registry did not start session cleanup")
	}
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Close during registry cleanup = %v, want context canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close ignored cancellation during registry cleanup")
	}
	if resources.closes.Load() != 0 || tasks.closes.Load() != 0 {
		t.Fatal("shared stores closed before root registry released its sessions")
	}
	unblock.Do(func() { close(release) })
	ctx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	if err := n.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if resources.closes.Load() != 1 || tasks.closes.Load() != 1 {
		t.Fatal("shared stores were not closed once after registry cleanup")
	}
}

func TestCloseRetainsDependencyErrorsWithoutRepeatingCleanup(t *testing.T) {
	n, err := New(&config.Config{
		AuditPath:        filepath.Join(t.TempDir(), "audit.jsonl"),
		TaskStoreEnabled: true, AdmissionMode: "off",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.Close(context.Background()) })
	resourceErr, taskErr := errors.New("close resource store"), errors.New("close task store")
	released := make(chan struct{})
	close(released)
	resources := &blockingCloseResources{
		Store: n.learned, entered: make(chan struct{}), release: released, closeErr: resourceErr,
	}
	n.learned = resources
	tasks := &closeCountingTasks{Store: n.tasks, closeErr: taskErr}
	n.tasks = tasks
	for range 2 {
		if err := n.Close(context.Background()); !errors.Is(err, resourceErr) || !errors.Is(err, taskErr) {
			t.Fatalf("Close = %v, want both dependency errors", err)
		}
	}
	if resources.closes.Load() != 1 || tasks.closes.Load() != 1 {
		t.Fatal("repeated Close repeated dependency cleanup")
	}
}

type blockingCloseResources struct {
	resourcestore.Store
	entered  chan struct{}
	release  chan struct{}
	closes   atomic.Int32
	closeErr error
}

func (s *blockingCloseResources) Close() error {
	if s.closes.Add(1) == 1 {
		close(s.entered)
	}
	<-s.release
	return errors.Join(s.Store.Close(), s.closeErr)
}

type closeCountingTasks struct {
	taskstore.Store
	closes   atomic.Int32
	closeErr error
}

func (s *closeCountingTasks) Close() error {
	s.closes.Add(1)
	return errors.Join(s.Store.Close(), s.closeErr)
}
