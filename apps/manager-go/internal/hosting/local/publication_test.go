package local

import (
	"context"
	"errors"
	"testing"

	"github.com/mcp-platform/contracts"
	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
)

type generationRegistry struct {
	reloads map[string]int
	fail    bool
}

func (r *generationRegistry) Reload(_ context.Context, id string, config contracts.McpServerConfig) (*mcpstate.ServerSnapshot, error) {
	r.reloads[id]++
	if r.fail {
		return nil, errors.New("discovery unavailable")
	}
	return &mcpstate.ServerSnapshot{ID: id, Config: config}, nil
}

func (r *generationRegistry) Remove(context.Context, string) error { return nil }

type progressiveSupervisor struct{ *reconcileSupervisor }

func (s *progressiveSupervisor) ReconcileWithProgress(ctx context.Context, sources []localprocess.Source, ready func(localprocess.Source)) ([]localprocess.Source, error) {
	active, err := s.Reconcile(ctx, sources)
	for _, source := range active {
		ready(source)
	}
	return active, err
}

func TestReconcileRefreshesRestartedProcessAtSameAddress(t *testing.T) {
	for _, progressive := range []bool{false, true} {
		t.Run(map[bool]string{false: "final", true: "progressive"}[progressive], func(t *testing.T) {
			root := t.TempDir()
			writeHostedSource(t, root, "alpha")
			writeHostedSource(t, root, "beta")
			generations := map[string]string{"alpha": "one", "beta": "two"}
			var supervisor Supervisor = &reconcileSupervisor{reconcile: func(_ context.Context, sources []localprocess.Source) ([]localprocess.Source, error) {
				for i := range sources {
					if sources[i].Spec.SourceRevision == "" {
						t.Fatal("source revision was not passed to the supervisor")
					}
					sources[i].URL = "http://127.0.0.1:9000/" + sources[i].ServiceID
					sources[i].Generation = generations[sources[i].ServiceID]
				}
				return sources, nil
			}}
			if progressive {
				supervisor = &progressiveSupervisor{supervisor.(*reconcileSupervisor)}
			}
			registry := &generationRegistry{reloads: map[string]int{}}
			host := New(Options{Directory: root, Supervisor: supervisor, Registry: registry})
			for i := 0; i < 2; i++ {
				if _, err := host.Reconcile(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			if registry.reloads["alpha"] != 1 || registry.reloads["beta"] != 1 {
				t.Fatalf("unchanged processes reloaded: %v", registry.reloads)
			}
			generations["alpha"] = "three"
			for i := 0; i < 2; i++ {
				if _, err := host.Reconcile(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			if registry.reloads["alpha"] != 2 || registry.reloads["beta"] != 1 {
				t.Fatalf("restart must refresh only alpha once: %v", registry.reloads)
			}
		})
	}
}

func TestFailedGenerationRegistrationIsRetried(t *testing.T) {
	root := t.TempDir()
	writeHostedSource(t, root, "alpha")
	generation := "one"
	supervisor := &reconcileSupervisor{reconcile: func(_ context.Context, sources []localprocess.Source) ([]localprocess.Source, error) {
		sources[0].URL = "http://127.0.0.1:9000/mcp"
		sources[0].Generation = generation
		return sources, nil
	}}
	registry := &generationRegistry{reloads: map[string]int{}}
	host := New(Options{Directory: root, Supervisor: supervisor, Registry: registry})
	if _, err := host.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	generation = "two"
	registry.fail = true
	if _, err := host.Reconcile(context.Background()); err == nil {
		t.Fatal("expected registration failure")
	}
	registry.fail = false
	for i := 0; i < 2; i++ {
		if _, err := host.Reconcile(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if registry.reloads["alpha"] != 3 {
		t.Fatalf("failed generation was not retried exactly once: %v", registry.reloads)
	}
}

func TestRegistrationWaitsForGatewayPublication(t *testing.T) {
	registry := &generationRegistry{reloads: map[string]int{}}
	failure := errors.New("gateway has not applied revision")
	host := New(Options{Registry: registry, Publish: func(context.Context) error { return failure }})
	config := contracts.McpServerConfig{Enabled: true, URL: "http://127.0.0.1:9000/mcp"}
	host.generations["alpha"] = "new-child"
	if err := host.synchronizeRegistry(context.Background(), map[string]contracts.McpServerConfig{"alpha": config}); !errors.Is(err, failure) {
		t.Fatalf("publication error=%v", err)
	}
	if registry.reloads["alpha"] != 0 {
		t.Fatal("registered new process against the Gateway's previous capability cache")
	}
	host.SetPublisher(nil)
	if err := host.synchronizeRegistry(context.Background(), map[string]contracts.McpServerConfig{"alpha": config}); err != nil {
		t.Fatal(err)
	}
	if registry.reloads["alpha"] != 1 {
		t.Fatal("registration was not retried after publication succeeded")
	}
}
