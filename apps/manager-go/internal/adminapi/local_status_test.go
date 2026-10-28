package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/control"
	localhosting "github.com/mcp-platform/manager/internal/hosting/local"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
)

type failingLocalProvider struct {
	localFixtureProvider
	err error
}

func (p *failingLocalProvider) ReconcileError(string) error { return p.err }

func TestLocalConfigurationFailureIsVisibleWithoutDisablingLiveClient(t *testing.T) {
	fixture := newAPIFixture(t, true)
	provider := &failingLocalProvider{err: errors.New("mcp.yaml: invalid local configuration")}
	host := localhosting.New(localhosting.Options{Directory: fixture.options.LocalSources.Directory(), Supervisor: provider, Registry: fixture.registry})
	if _, err := host.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	fixture.configure(func(options *control.Options) { options.LocalSources = host })
	for _, failed := range []bool{true, false} {
		if !failed {
			provider.err = nil
		}
		response := do(t, fixture.api, http.MethodGet, "/api/servers", "")
		if response.Code != http.StatusOK {
			t.Fatalf("GET servers: %d %s", response.Code, response.Body.String())
		}
		var views []apiServerView
		if err := json.Unmarshal(response.Body.Bytes(), &views); err != nil {
			t.Fatal(err)
		}
		var local *apiServerView
		for i := range views {
			if views[i].ID == "local-1" {
				local = &views[i]
				break
			}
		}
		if local == nil || local.Status != mcpstate.ServerConnected || len(local.Tools) == 0 {
			t.Fatalf("usable local child was lost: %+v", local)
		}
		if failed {
			if !strings.Contains(local.Error, "invalid local configuration") || local.Catalog == nil || local.Catalog.ObservedState != contracts.ObservedError {
				t.Fatalf("local configuration error missing from API: %+v", local)
			}
		} else if local.Error != "" || local.Catalog == nil || local.Catalog.ObservedState != contracts.ObservedConnected {
			t.Fatalf("recovered API view is stale: %+v", local)
		}
		live, ok := fixture.registry.Get("local-1")
		if !ok || live.Status != mcpstate.ServerConnected || live.Error != "" {
			t.Fatal("presentation error mutated the registry")
		}
	}
}
