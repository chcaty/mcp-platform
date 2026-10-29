package local

import (
	"context"
	"errors"
	"testing"
	"time"

	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
	mcpsource "github.com/mcp-platform/manager/internal/source"
	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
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

func TestHostUsesConfiguredSourceWatch(t *testing.T) {
	for _, file := range []string{"version.yaml", "version.txt"} {
		t.Run(file, func(t *testing.T) {
			root := t.TempDir()
			writeHostedSource(t, root, "alpha")
			testfiles.Write(t, root, "alpha/"+file, "before")
			revisions := make(chan string, 4)
			supervisor := &reconcileSupervisor{reconcile: func(_ context.Context, sources []localprocess.Source) ([]localprocess.Source, error) {
				revisions <- sources[0].Spec.SourceRevision
				sources[0].URL = "http://127.0.0.1:9000/mcp"
				return sources, nil
			}}
			host := New(Options{Directory: root, Supervisor: supervisor, WatchInterval: 20 * time.Millisecond,
				Watch: mcpsource.LocalWatchOptions{Files: []string{"version.txt"}}})
			t.Cleanup(func() { host.Stop(context.Background()) })
			if host.StartReconcileLoop(t.Context()) == nil {
				t.Fatal("watcher did not start")
			}
			var before string
			select {
			case before = <-revisions:
			case <-time.After(5 * time.Second):
				t.Fatal("initial discovery did not run")
			}
			testfiles.Write(t, root, "alpha/"+file, "changed")
			select {
			case after := <-revisions:
				if after == before {
					t.Fatal("watcher and discovery disagreed about the configured file")
				}
			case <-time.After(1200 * time.Millisecond):
				t.Fatal("configured file and poll interval were not applied")
			}
		})
	}
}
