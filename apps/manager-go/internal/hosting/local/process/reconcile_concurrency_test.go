package process

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/manager/internal/foundation/httpx"
)

type reconcileRun struct {
	active []Source
	err    error
	done   chan struct{}
	cancel context.CancelFunc
}

func reconcileAsync(t *testing.T, provider *Supervisor, sources []Source, ready func(Source)) *reconcileRun {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	run := &reconcileRun{done: make(chan struct{}), cancel: cancel}
	go func() {
		run.active, run.err = provider.ReconcileWithProgress(ctx, sources, ready)
		close(run.done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-run.done:
		case <-time.After(10 * time.Second):
			t.Error("reconcile did not finish after cancellation")
		}
		if err := provider.StopAll(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return run
}

func TestReconcilePublishesFastSourceBeforeSlowHealthGate(t *testing.T) {
	provider := NewSupervisor(Options{Root: t.TempDir(), StartTimeout: 10 * time.Second})
	slowStarted, releaseSlow := make(chan struct{}), make(chan struct{})
	var once sync.Once
	provider.probe = func(ctx context.Context, endpoint string, _ time.Duration) bool {
		if strings.HasSuffix(endpoint, "/slow") {
			once.Do(func() { close(slowStarted) })
			select {
			case <-releaseSlow:
			case <-ctx.Done():
				return false
			}
		}
		return true
	}
	sources := []Source{
		{ServiceID: "slow", Enabled: true, Spec: Spec{ServiceID: "slow", Directory: t.TempDir(), Command: sleeper(), HealthPath: "/slow"}},
		{ServiceID: "fast", Enabled: true, Spec: Spec{ServiceID: "fast", Directory: t.TempDir(), Command: sleeper(), HealthPath: "/fast"}},
	}
	ready := make(chan Source, len(sources))
	run := reconcileAsync(t, provider, sources, func(source Source) { ready <- source })
	select {
	case <-slowStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("slow source did not start")
	}
	select {
	case source := <-ready:
		if source.ServiceID != "fast" {
			t.Fatalf("first ready source = %s, want fast", source.ServiceID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("fast source waited behind the slow source's health gate")
	}
	close(releaseSlow)
	select {
	case <-run.done:
	case <-time.After(5 * time.Second):
		t.Fatal("reconcile did not finish after releasing the slow source")
	}
	if run.err != nil || len(run.active) != 2 || run.active[0].ServiceID != "slow" || run.active[1].ServiceID != "fast" {
		t.Fatalf("results must retain input order: active=%+v err=%v", run.active, run.err)
	}
}

func TestCanceledReconcileBoundsStartsAndReapsAllCandidates(t *testing.T) {
	provider := NewSupervisor(Options{Root: t.TempDir(), StartTimeout: 10 * time.Second})
	started := make(chan *localProcess, 6)
	provider.probe = func(ctx context.Context, endpoint string, _ time.Duration) bool {
		parsed, _ := url.Parse(endpoint)
		started <- provider.process(strings.TrimPrefix(parsed.Path, "/"))
		<-ctx.Done()
		return false
	}
	var sources []Source
	for i := 0; i < 6; i++ {
		id := fmt.Sprintf("service-%d", i)
		sources = append(sources, Source{ServiceID: id, Enabled: true, Spec: Spec{
			ServiceID: id, Directory: t.TempDir(), Command: sleeper(), HealthPath: "/" + id,
		}})
	}
	run := reconcileAsync(t, provider, sources, nil)
	children := make([]*localProcess, 0, 4)
	for range 4 {
		select {
		case child := <-started:
			children = append(children, child)
		case <-time.After(5 * time.Second):
			t.Fatal("independent starts did not reach the health gate")
		}
	}
	run.cancel()
	select {
	case <-run.done:
	case <-time.After(10 * time.Second):
		t.Fatal("reconcile did not reap canceled candidates")
	}
	if !errors.Is(run.err, context.Canceled) {
		t.Fatalf("reconcile error = %v, want canceled", run.err)
	}
	if len(started) != 0 || len(provider.List()) != 0 {
		t.Fatal("cancellation admitted more work or left a candidate registered")
	}
	for _, child := range children {
		if child == nil || processGroupAlive(child.pid) {
			t.Fatal("reconcile returned with an unreaped child")
		}
		select {
		case <-child.done:
		default:
			t.Fatal("reconcile returned before its child exited")
		}
	}
}

func TestConcurrentReconcileReservesSharedRequestedPort(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	barrier := filepath.Join(t.TempDir(), "listen")
	provider := NewSupervisor(Options{Root: t.TempDir(), StartTimeout: 10 * time.Second})
	entered, release := make(chan *localProcess, 2), make(chan struct{})
	once := map[string]*sync.Once{"alpha": {}, "beta": {}}
	provider.probe = func(ctx context.Context, endpoint string, timeout time.Duration) bool {
		parsed, _ := url.Parse(endpoint)
		id := strings.TrimPrefix(parsed.Path, "/")
		once[id].Do(func() { entered <- provider.process(id) })
		select {
		case <-release:
		case <-ctx.Done():
			return false
		}
		return httpx.Probe(ctx, endpoint, timeout)
	}
	var sources []Source
	for _, id := range []string{"alpha", "beta"} {
		sources = append(sources, Source{ServiceID: id, Enabled: true, Spec: Spec{
			ServiceID: id, Directory: t.TempDir(), Port: port, HealthPath: "/" + id,
			Command: []string{executable, "-test.run=^TestLocalBarrierHTTPChild$"},
			Env:     map[string]string{"MCP_TEST_HTTP_CHILD": "1", "MCP_TEST_LISTEN_BARRIER": barrier},
		}})
	}
	run := reconcileAsync(t, provider, sources, nil)
	var children []*localProcess
	for range 2 {
		select {
		case child := <-entered:
			children = append(children, child)
		case <-time.After(5 * time.Second):
			t.Fatal("parallel children did not both reach the pre-listener gate")
		}
	}
	if children[0].port == children[1].port {
		t.Fatalf("parallel services selected the same port %d before either listener bound", children[0].port)
	}
	if err := os.WriteFile(barrier, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	close(release)
	select {
	case <-run.done:
	case <-time.After(5 * time.Second):
		t.Fatal("parallel listeners did not become healthy")
	}
	if run.err != nil || len(run.active) != 2 {
		t.Fatalf("both services must listen: active=%+v err=%v", run.active, run.err)
	}
}

func TestLocalBarrierHTTPChild(t *testing.T) {
	if os.Getenv("MCP_TEST_HTTP_CHILD") != "1" {
		return
	}
	for {
		if _, err := os.Stat(os.Getenv("MCP_TEST_LISTEN_BARRIER")); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	TestLocalHTTPChild(t)
}
