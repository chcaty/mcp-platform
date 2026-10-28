package control

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	localhosting "github.com/mcp-platform/manager/internal/hosting/local"
	mcpregistry "github.com/mcp-platform/manager/internal/mcp/registry"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	"github.com/mcp-platform/manager/internal/servicecatalog"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	"github.com/mcp-platform/manager/internal/testfixture"
)

func TestLocalConfigurationErrorSurvivesConnectedObservation(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeLocalSource(t, root, "weather", "id: weather\ndevelopment:\n  startCommand: [server]\n")
	harness := newLocalSourceHarness(t, root)
	gateway := testfixture.NewGateway(t)
	registry := mcpregistry.New(mcpregistry.Options{GatewayBaseURL: gateway.URL})
	t.Cleanup(func() { _ = registry.CloseAll(context.Background()) })
	host := localhosting.New(localhosting.Options{Directory: root, Supervisor: harness.provider, Registry: registry})
	if _, err := host.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	catalog := servicecatalog.New(docstore.NewFile(filepath.Join(t.TempDir(), "services.json"), servicecatalog.CreateDefault, servicecatalog.NormalizeDocument))
	plane := New(Options{Registry: registry, LocalSources: host, ServiceCatalog: catalog})
	for _, failed := range []bool{true, false} {
		if failed {
			harness.provider.errors["weather"] = errors.New("mcp.yaml: invalid development command")
		} else {
			delete(harness.provider.errors, "weather")
		}
		if err := plane.RefreshCatalog(ctx); err != nil {
			t.Fatal(err)
		}
		entry := catalog.Get("weather")
		if entry == nil {
			t.Fatal("local source disappeared")
		}
		if failed {
			if entry.ObservedState != contracts.ObservedError || !strings.Contains(entry.Error, "invalid development command") {
				t.Fatalf("connected observation hid configuration failure: %+v", entry)
			}
		} else if entry.ObservedState != contracts.ObservedConnected || entry.Error != "" {
			t.Fatalf("recovered source retained its old error: %+v", entry)
		}
		if entry.Capabilities == nil || len(entry.Capabilities.Tools) == 0 {
			t.Fatal("working child's capabilities were discarded")
		}
		snapshot, ok := registry.Get("weather")
		if !ok || snapshot.Status != mcpstate.ServerConnected || snapshot.Error != "" {
			t.Fatal("configuration error changed the live MCP connection")
		}
	}
}
