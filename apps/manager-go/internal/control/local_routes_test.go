package control

import (
	"context"
	"testing"

	"github.com/mcp-platform/contracts"
	gatewaypublish "github.com/mcp-platform/manager/internal/gateway/publish"
	localhosting "github.com/mcp-platform/manager/internal/hosting/local"
	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
)

type generationLocalProvider struct {
	localProviderStub
	generation string
}

func TestLocalSourcePreparationErrorReachesSupervisor(t *testing.T) {
	t.Setenv("MCP_TEST_LOCAL_MISSING_SECRET", "")
	root := t.TempDir()
	writeLocalSource(t, root, "weather", "id: weather\ndevelopment:\n  startCommand: [server]\n")
	harness := newLocalSourceHarness(t, root)
	ctx := context.Background()
	if err := harness.overrides.Set(ctx, "weather", contracts.DeploymentEnvOverrides{
		"TOKEN": {Kind: "secret", SecretRef: "env:MCP_TEST_LOCAL_MISSING_SECRET"},
	}); err != nil {
		t.Fatal(err)
	}
	host := localhosting.New(localhosting.Options{Directory: root, Supervisor: harness.provider, Overrides: harness.overrides})
	if _, err := host.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	sets := harness.provider.desiredSets()
	if len(sets) != 1 || len(sets[0]) != 1 || sets[0][0].PreparationError == nil {
		t.Fatal("failed secret resolution was passed to the supervisor as a runnable fallback")
	}
	if host.ServiceError("weather") == nil {
		t.Fatal("preparation error is not visible to the operator")
	}
}

func (p *generationLocalProvider) Reconcile(ctx context.Context, sources []localprocess.Source) ([]localprocess.Source, error) {
	active, err := p.localProviderStub.Reconcile(ctx, sources)
	for i := range active {
		active[i].Generation = p.generation
	}
	return active, err
}

func TestLocalRestartPublishesCapabilityRevisionAtSameURL(t *testing.T) {
	root := t.TempDir()
	writeLocalSource(t, root, "weather", "id: weather\ndevelopment:\n  startCommand: [server]\n")
	provider := &generationLocalProvider{generation: "first-child"}
	host := localhosting.New(localhosting.Options{Directory: root, Supervisor: provider})
	publisher := gatewaypublish.NewPublisher(nil)
	plane := New(Options{LocalSources: host, Gateway: publisher})
	host.SetPublisher(plane.PublishRoutes)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if _, err := host.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
	}
	first := publisher.Current()
	if first == nil || first.Document.Servers["weather"].CapabilityRevision != "first-child" {
		t.Fatalf("initial routes = %+v", first)
	}
	provider.generation = "second-child"
	if _, err := host.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	next := publisher.Current()
	if next.Revision != first.Revision+1 || next.Document.Servers["weather"].CapabilityRevision != "second-child" {
		t.Fatalf("restart did not advance capability revision: %+v", next)
	}
	if next.Document.Servers["weather"].URL != first.Document.Servers["weather"].URL {
		t.Fatal("test must keep endpoint unchanged")
	}
	if _, err := host.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if publisher.Current().Revision != next.Revision {
		t.Fatal("unchanged child produced another route revision")
	}
}
