package adminapi

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/mcp-platform/manager/internal/control"
	localhosting "github.com/mcp-platform/manager/internal/hosting/local"
	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
)

type applyingLocalProvider struct {
	localFixtureProvider
	received []localprocess.Source
	failure  error
}

func (p *applyingLocalProvider) Reconcile(ctx context.Context, sources []localprocess.Source) ([]localprocess.Source, error) {
	p.received = sources
	return p.localFixtureProvider.Reconcile(ctx, sources)
}

func (p *applyingLocalProvider) ReconcileError(string) error { return p.failure }

func TestLocalRuntimeSaveAppliesAndReportsFailure(t *testing.T) {
	fixture := newAPIFixture(t, true)
	provider := &applyingLocalProvider{}
	host := localhosting.New(localhosting.Options{Directory: fixture.options.LocalSources.Directory(), Supervisor: provider, Overrides: fixture.options.LocalRuntime})
	if _, err := host.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	fixture.configure(func(options *control.Options) { options.LocalSources = host })
	provider.received = nil
	response := do(t, fixture.api, http.MethodPut, "/api/servers/local-1/local-runtime-config", `{"envOverrides":{"MODE":{"kind":"literal","value":"new"}}}`)
	if response.Code != http.StatusOK {
		t.Fatalf("save: %d %s", response.Code, response.Body.String())
	}
	if len(provider.received) != 1 || provider.received[0].Spec.Env["MODE"] != "new" {
		t.Fatal("save did not apply the desired environment")
	}
	provider.failure = errors.New("child health check failed")
	response = do(t, fixture.api, http.MethodPut, "/api/servers/local-1/local-runtime-config", `{"envOverrides":{"MODE":{"kind":"literal","value":"retry"}}}`)
	if response.Code < 400 {
		t.Fatal("failed application was reported as successful")
	}
	if got := fixture.options.LocalRuntime.Get("local-1"); got == nil || (*got)["MODE"].Value != "retry" {
		t.Fatal("desired config was discarded instead of retained for recovery")
	}
}

func TestUnknownLocalRuntimeSaveDoesNotPersist(t *testing.T) {
	fixture := newAPIFixture(t, true)
	response := do(t, fixture.api, http.MethodPut, "/api/servers/unknown/local-runtime-config", `{"envOverrides":{"MODE":{"kind":"literal","value":"orphan"}}}`)
	if response.Code != http.StatusNotFound {
		t.Fatalf("save unknown: %d %s", response.Code, response.Body.String())
	}
	if fixture.options.LocalRuntime.Get("unknown") != nil {
		t.Fatal("404 response persisted an orphan configuration")
	}
}
