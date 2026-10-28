package local

import (
	"context"
	"errors"
	"testing"
	"time"

	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

type reconcileSupervisor struct {
	reconcile func(context.Context, []localprocess.Source) ([]localprocess.Source, error)
	failure   error
}

func (s *reconcileSupervisor) Reconcile(ctx context.Context, sources []localprocess.Source) ([]localprocess.Source, error) {
	return s.reconcile(ctx, sources)
}

func (s *reconcileSupervisor) ReconcileError(string) error { return s.failure }

func TestReconcileCanceledWhileWaiting(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	supervisor := &reconcileSupervisor{reconcile: func(ctx context.Context, sources []localprocess.Source) ([]localprocess.Source, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return sources, nil
	}}
	host := New(Options{Directory: t.TempDir(), Supervisor: supervisor})
	first := make(chan error, 1)
	go func() { _, err := host.Reconcile(context.Background()); first <- err }()
	<-entered
	t.Cleanup(func() { close(release); <-first })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	second := make(chan error, 1)
	go func() { _, err := host.Reconcile(ctx); second <- err }()
	select {
	case err := <-second:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Reconcile() = %v, want cancellation", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled reconciliation waited for another service startup")
	}
}

func TestHostStopCancelsReconciliationAndRejectsNewWork(t *testing.T) {
	entered := make(chan struct{})
	supervisor := &reconcileSupervisor{reconcile: func(ctx context.Context, _ []localprocess.Source) ([]localprocess.Source, error) {
		close(entered)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	host := New(Options{Directory: t.TempDir(), Supervisor: supervisor})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := host.Reconcile(ctx); done <- err }()
	<-entered
	stopCtx, stopCancel := context.WithTimeout(context.Background(), time.Second)
	defer stopCancel()
	host.Stop(stopCtx)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Reconcile() = %v", err)
		}
	case <-stopCtx.Done():
		t.Fatal("Stop did not cancel active reconciliation")
	}
	if _, err := host.Reconcile(context.Background()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Reconcile after Stop = %v", err)
	}
}

func writeHostedSource(t *testing.T, root, id string) {
	t.Helper()
	testfiles.Write(t, root, id+"/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, root, id+"/mcp.yaml", "id: "+id+"\ndevelopment:\n  startCommand: [server]\n")
}
