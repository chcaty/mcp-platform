package process

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestReconcileRestartsOnlyChangedSource(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	provider := NewSupervisor(Options{Root: t.TempDir(), StartTimeout: 5 * time.Second})
	t.Cleanup(func() { _ = provider.StopAll(context.Background()) })
	sources := make([]Source, 0, 2)
	for _, id := range []string{"alpha", "beta"} {
		sources = append(sources, Source{ServiceID: id, Enabled: true, Spec: Spec{
			ServiceID: id, Directory: t.TempDir(), MCPPath: "/mcp", SourceRevision: "original",
			Command: []string{executable, "-test.run=^TestLocalHTTPChild$"},
			Env:     map[string]string{"MCP_TEST_HTTP_CHILD": "1"},
		}})
	}
	reconcile := func() []Source {
		t.Helper()
		var ready []Source
		active, err := provider.ReconcileWithProgress(context.Background(), sources, func(source Source) {
			ready = append(ready, source)
		})
		if err != nil || len(active) != 2 || len(ready) != 2 {
			t.Fatalf("reconcile: active=%d ready=%d err=%v alpha=%v beta=%v", len(active), len(ready), err,
				provider.ReconcileError("alpha"), provider.ReconcileError("beta"))
		}
		generations := make(map[string]string, len(ready))
		for _, source := range ready {
			generations[source.ServiceID] = source.Generation
		}
		for _, source := range active {
			if source.Generation != generations[source.ServiceID] {
				t.Fatalf("progress and final generations differ for %s", source.ServiceID)
			}
		}
		return active
	}
	first := reconcile()
	alpha, beta := provider.process("alpha"), provider.process("beta")
	unchanged := reconcile()
	if provider.process("alpha") != alpha || provider.process("beta") != beta {
		t.Fatal("unchanged revisions replaced a child")
	}
	if first[0].Generation != unchanged[0].Generation || first[1].Generation != unchanged[1].Generation {
		t.Fatal("reusing children changed their generation")
	}
	sources[0].Spec.SourceRevision = "changed"
	updated := reconcile()
	if next := provider.process("alpha"); next == alpha || next == nil || alpha.alive() {
		t.Fatal("changed source did not replace its child")
	}
	if provider.process("beta") != beta || !beta.alive() {
		t.Fatal("changing alpha also restarted beta")
	}
	if updated[0].URL != first[0].URL {
		t.Fatal("source restart changed the assigned endpoint")
	}
	if first[0].Generation == "" || first[1].Generation == "" || updated[0].Generation == first[0].Generation {
		t.Fatal("source restart did not change its nonempty generation")
	}
	if updated[1].Generation != first[1].Generation {
		t.Fatal("unchanged sibling generation changed")
	}
	if updated[0].Spec.SourceRevision != "changed" {
		t.Fatal("active source did not return its applied revision")
	}
}

func TestReconcileKeepsPreviousGenerationWhenRestartValidationFails(t *testing.T) {
	provider := localTestSupervisor(t)
	sources := []Source{{ServiceID: "alpha", Enabled: true, Spec: Spec{
		ServiceID: "alpha", Command: sleeper(), Directory: t.TempDir(), SourceRevision: "original",
	}}}
	first, err := provider.Reconcile(context.Background(), sources)
	if err != nil || len(first) != 1 {
		t.Fatalf("initial reconcile: %v, %v", first, err)
	}
	child := provider.process("alpha")
	// Invalid commands fail validation before touching the old child.
	sources[0].Spec.Command = nil
	sources[0].Spec.SourceRevision = "broken"
	active, err := provider.Reconcile(context.Background(), sources)
	if err != nil || len(active) != 1 || provider.ReconcileError("alpha") == nil {
		t.Fatalf("restart validation failure: %v, %v, %v", active, err, provider.ReconcileError("alpha"))
	}
	if provider.process("alpha") != child || !child.alive() {
		t.Fatal("failed restart validation stopped the existing child")
	}
	if first[0].Generation == "" || active[0].Generation != first[0].Generation || active[0].Spec.SourceRevision != "original" {
		t.Fatal("fallback must describe the existing child's generation and revision")
	}
}

func TestReconcileRefusesWorkAfterStop(t *testing.T) {
	provider := localTestSupervisor(t)
	if err := provider.StopAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	active, err := provider.Reconcile(context.Background(), []Source{{ServiceID: "late", Enabled: true, Spec: Spec{
		ServiceID: "late", Command: sleeper(), Directory: t.TempDir(),
	}}})
	if err == nil || len(active) != 0 || len(provider.List()) != 0 {
		t.Fatalf("stopped supervisor accepted work: active=%v err=%v", active, err)
	}
}

func TestCanceledReconcilePreservesDesiredChildren(t *testing.T) {
	provider := localTestSupervisor(t)
	sources := []Source{{ServiceID: "alpha", Enabled: true, Spec: Spec{
		ServiceID: "alpha", Command: sleeper(), Directory: t.TempDir(),
	}}}
	if active, err := provider.Reconcile(context.Background(), sources); err != nil || len(active) != 1 {
		t.Fatalf("initial reconcile: %v, %v", active, err)
	}
	child := provider.process("alpha")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := provider.Reconcile(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled reconcile = %v, want context.Canceled", err)
	}
	if provider.process("alpha") != child || !child.alive() || provider.abandonStart("alpha") {
		t.Fatal("canceled reconcile changed the desired set")
	}
}

func TestCanceledStartReapsChildBeforeReturning(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	provider := NewSupervisor(Options{Root: t.TempDir(), StartTimeout: 5 * time.Second})
	t.Cleanup(func() { _ = provider.StopAll(context.Background()) })
	started := make(chan *localProcess, 1)
	provider.probe = func(ctx context.Context, _ string, _ time.Duration) bool {
		started <- provider.process("alpha")
		<-ctx.Done()
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	sources := []Source{{ServiceID: "alpha", Enabled: true, Spec: Spec{
		ServiceID: "alpha", Directory: t.TempDir(), Command: []string{executable, "-test.run=^TestLocalHTTPChild$"},
		Env: map[string]string{"MCP_TEST_HTTP_CHILD": "1"},
	}}}
	completed := make(chan error, 1)
	go func() {
		_, err := provider.Reconcile(ctx, sources)
		completed <- err
	}()
	var child *localProcess
	select {
	case child = <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("child did not enter health check")
	}
	cancel()
	select {
	case err := <-completed:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled start = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("canceled start did not finish cleanup")
	}
	select {
	case <-child.done:
	default:
		t.Fatal("start returned before its child was reaped")
	}
	if provider.process("alpha") != nil || processGroupAlive(child.pid) {
		t.Fatal("canceled start left a supervised child")
	}
}
