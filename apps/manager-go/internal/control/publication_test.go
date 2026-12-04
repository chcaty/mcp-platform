package control

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mcp-platform/contracts"
	gatewaypublish "github.com/mcp-platform/manager/internal/gateway/publish"
	localhosting "github.com/mcp-platform/manager/internal/hosting/local"
	configstore "github.com/mcp-platform/manager/internal/storage/config"
)

func TestConfigRoutesCredentialPrecedence(t *testing.T) {
	manifest := &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "env:MANIFEST_TOKEN"}
	override := &contracts.DownstreamAuthentication{Type: "api-key", SecretRef: "env:CONSOLE_KEY", Header: "X-API-Key"}
	for _, tt := range []struct {
		name string
		auth map[string]*contracts.DownstreamAuthentication
		want *contracts.DownstreamAuthentication
	}{
		{name: "manifest fallback", want: manifest},
		{name: "nil override retains manifest", auth: map[string]*contracts.DownstreamAuthentication{"weather": nil}, want: manifest},
		{name: "console overrides manifest", auth: map[string]*contracts.DownstreamAuthentication{"weather": override}, want: override},
	} {
		t.Run(tt.name, func(t *testing.T) {
			config := &contracts.PlatformConfig{
				MCPServers: map[string]contracts.McpServerConfig{
					"weather": {
						Transport: "http", URL: "https://weather.example/mcp",
						Enabled: true, Expose: false,
						Headers: map[string]string{"X-Tenant": "weather"}, Authentication: manifest,
					},
					"disabled": {Enabled: false, Expose: true, Authentication: override},
				},
				DownstreamAuth: tt.auth,
			}
			routes := ConfigRoutes(config)
			if len(routes) != 1 {
				t.Fatalf("expected only the enabled route, got %v", routes)
			}
			route, ok := routes["weather"]
			if !ok {
				t.Fatal("enabled, non-exposed service must remain routable")
			}
			if !reflect.DeepEqual(route.Authentication, tt.want) {
				t.Errorf("authentication = %#v, want %#v", route.Authentication, tt.want)
			}
			if route.Expose || route.DisplayName != "weather" || route.URL != "https://weather.example/mcp" || route.Transport != "http" {
				t.Errorf("route metadata changed: %#v", route)
			}
			if !reflect.DeepEqual(route.Headers, config.MCPServers["weather"].Headers) {
				t.Errorf("route headers = %v", route.Headers)
			}
			if config.MCPServers["weather"].Authentication != manifest {
				t.Fatal("route publication replaced the persisted manifest credentials")
			}
		})
	}
}

func TestPublishRoutesAppliesCredentialsToHostedServices(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	writeLocalSource(t, root, "local", "id: local\ndevelopment:\n  startCommand: [server]\n")
	host := localhosting.New(localhosting.Options{Directory: root, Supervisor: &generationLocalProvider{generation: "child"}})
	if _, err := host.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	store := configstore.NewFile(filepath.Join(t.TempDir(), "config.json"))
	if _, err := store.Load(ctx); err != nil {
		t.Fatal(err)
	}
	credential := &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "env:REVIEW_TOKEN"}
	for _, id := range []string{"local", "deployed", "absent"} {
		if err := store.SetDownstreamAuth(ctx, id, credential); err != nil {
			t.Fatal(err)
		}
	}
	deployments := seededDeployments(t, ctx, map[string]contracts.Deployment{
		"deployed": {ID: "deployed", McpID: "deployed", State: contracts.DeploymentHealthy, InternalURL: "http://deployed.test/mcp", Image: "image:v1"},
	})
	publisher := gatewaypublish.NewPublisher(nil)
	plane := New(Options{Config: store, LocalSources: host, Deployments: deployments, Gateway: publisher})
	if err := plane.publishRoutesFromState(ctx, false, false); err != nil {
		t.Fatal(err)
	}
	routes := publisher.Current().Document.Servers
	if len(routes) != 2 {
		t.Fatalf("credential for an absent service must not create a route: %v", routes)
	}
	for _, id := range []string{"local", "deployed"} {
		if !reflect.DeepEqual(routes[id].Authentication, credential) {
			t.Errorf("%s authentication = %#v, want %#v", id, routes[id].Authentication, credential)
		}
	}
	if routes["local"].CapabilityRevision != "child" || routes["deployed"].CapabilityRevision != "image:v1" {
		t.Fatal("applying credentials changed the running service identity")
	}
	if host.Routes()["local"].Authentication != nil {
		t.Fatal("credential override mutated the source route")
	}
	if err := store.SetDownstreamAuth(ctx, "local", nil); err != nil {
		t.Fatal(err)
	}
	if err := plane.publishRoutesFromState(ctx, false, false); err != nil {
		t.Fatal(err)
	}
	if publisher.Current().Document.Servers["local"].Authentication != nil {
		t.Fatal("removing credentials left the previous authentication on the route")
	}
}
