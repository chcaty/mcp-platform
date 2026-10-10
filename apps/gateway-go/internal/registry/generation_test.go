package registry

import (
	"context"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestForkDoesNotMutateOrRetireActiveConnections(t *testing.T) {
	fake := newFakeMCP(t)
	r := New()
	defer r.CloseAll()
	cfg := RouteConfig{URL: fake.srv.URL, Enabled: true, Pods: []contracts.RoutePodEntry{{PodID: "p", URL: fake.srv.URL, Status: "ready"}}}
	if err := r.Reload(t.Context(), "s", cfg); err != nil {
		t.Fatal(err)
	}
	candidate := r.Fork()
	defer candidate.CloseAll()
	cfg.Pods = []contracts.RoutePodEntry{{PodID: "p", URL: fake.srv.URL, Status: "draining"}}
	if err := candidate.Reload(t.Context(), "s", cfg); err != nil {
		t.Fatal(err)
	}
	if len(r.RoutablePods("s")) != 1 || len(candidate.RoutablePods("s")) != 0 {
		t.Fatal("candidate changed live pod routing status")
	}
	candidate.Remove("s")
	if _, err := r.RawRequest(t.Context(), "s", "p", "tools/call", map[string]any{"name": "echo"}, 1); err != nil {
		t.Fatalf("discarded candidate retired live session: %v", err)
	}
}

func TestGenerationOwnershipKeepsRetainedSessionAlive(t *testing.T) {
	fake := newFakeMCP(t)
	r := New()
	if err := r.Reload(t.Context(), "s", RouteConfig{URL: fake.srv.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	fork := r.Fork()
	defer fork.CloseAll()
	if err := r.CloseAllContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := fork.RawRequest(t.Context(), "s", "", "tools/call", map[string]any{"name": "echo"}, 1); err != nil {
		t.Fatal(err)
	}
}
