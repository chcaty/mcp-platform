package control

import (
	"reflect"
	"testing"

	"github.com/mcp-platform/contracts"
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
