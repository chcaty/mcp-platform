package local

import (
	"context"
	"errors"
	"testing"

	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
)

func TestWatchedReconcileRetriesIndividualServiceFailures(t *testing.T) {
	root := t.TempDir()
	writeHostedSource(t, root, "alpha")
	writeHostedSource(t, root, "beta")
	failure := errors.New("child not healthy")
	supervisor := &reconcileSupervisor{
		failure: failure,
		reconcile: func(_ context.Context, sources []localprocess.Source) ([]localprocess.Source, error) {
			sources[1].URL = "http://127.0.0.1:9000/beta"
			return sources[1:], nil
		},
	}
	host := New(Options{Directory: root, Supervisor: supervisor})
	if err := host.reconcileWatchedSources(context.Background()); !errors.Is(err, failure) {
		t.Fatalf("watch error = %v, want retryable child failure", err)
	}
	if _, ok := host.Configs()["beta"]; !ok {
		t.Fatal("healthy sibling was not published")
	}
	supervisor.failure = nil
	if err := host.reconcileWatchedSources(context.Background()); err != nil {
		t.Fatal(err)
	}
}
