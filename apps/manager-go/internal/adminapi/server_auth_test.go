package adminapi

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/mcp-platform/manager/internal/control"
	localhosting "github.com/mcp-platform/manager/internal/hosting/local"
	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
	configstore "github.com/mcp-platform/manager/internal/storage/config"
)

type preparingAuthProvider struct{ localFixtureProvider }

func (preparingAuthProvider) Reconcile(context.Context, []localprocess.Source) ([]localprocess.Source, error) {
	return nil, nil
}

func TestHostedServerCredentialsBeforeRegistryRegistration(t *testing.T) {
	for _, scenario := range []struct {
		name, id  string
		preparing bool
	}{
		{name: "ready local process", id: "local-1"},
		{name: "preparing local process", id: "local-1", preparing: true},
		{name: "deployment", id: "dep-1"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			id := scenario.id
			fixture := newAPIFixture(t, true)
			if scenario.preparing {
				host := localhosting.New(localhosting.Options{Directory: filepath.Join(fixture.dir, "sources"), Supervisor: preparingAuthProvider{}})
				if _, err := host.Reconcile(t.Context()); err != nil {
					t.Fatal(err)
				}
				fixture.configure(func(options *control.Options) { options.LocalSources = host })
			}
			store := configstore.NewFile(filepath.Join(t.TempDir(), "config.json"))
			if _, err := store.Load(t.Context()); err != nil {
				t.Fatal(err)
			}
			fixture.configure(func(options *control.Options) { options.Config = store })
			if err := fixture.registry.Remove(t.Context(), id); err != nil {
				t.Fatal(err)
			}
			// A missing/invalid credential can prevent the initial connection.
			// The operator must still be able to read and repair its binding.
			response := do(t, fixture.api, http.MethodGet, "/api/servers/"+id+"/authentication", "")
			if response.Code != http.StatusOK {
				t.Fatalf("read authentication: %d %s", response.Code, response.Body.String())
			}
			response = do(t, fixture.api, http.MethodPut, "/api/servers/"+id+"/authentication", `{"type":"bearer","secretRef":"env:REPAIRED_TOKEN"}`)
			if response.Code != http.StatusOK {
				t.Fatalf("repair authentication: %d %s", response.Code, response.Body.String())
			}
			if saved := store.Get().DownstreamAuth[id]; saved == nil || saved.SecretRef != "env:REPAIRED_TOKEN" {
				t.Fatal("repaired credential was not persisted")
			}
			if response := do(t, fixture.api, http.MethodGet, "/api/servers/unknown/authentication", ""); response.Code != http.StatusNotFound {
				t.Fatalf("unknown service returned %d", response.Code)
			}
		})
	}
}
