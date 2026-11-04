package adminapi

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/control"
	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
	"github.com/mcp-platform/manager/internal/platform"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func TestServerOriginGitModeWithLocalRuntimeStore(t *testing.T) {
	for _, staleOverride := range []bool{false, true} {
		name := "empty store"
		if staleOverride {
			name = "stale override"
		}
		t.Run(name, func(t *testing.T) {
			fixture := newAPIFixture(t, false)
			store := localprocess.NewConfigStore(docstore.NewFile(
				filepath.Join(fixture.dir, "local-runtime.json"),
				localprocess.DefaultConfig, localprocess.NormalizeConfig))
			if err := store.Load(t.Context()); err != nil {
				t.Fatal(err)
			}
			if staleOverride {
				if err := store.Set(t.Context(), "dep-1", contracts.DeploymentEnvOverrides{
					"OLD": {Kind: "literal", Value: "value"},
				}); err != nil {
					t.Fatal(err)
				}
			}
			fixture.configure(func(options *control.Options) { options.LocalRuntime = store })

			response := do(t, fixture.api, http.MethodGet, "/api/servers/dep-1/origin", "")
			if response.Code != http.StatusOK {
				t.Errorf("origin status = %d, want 200; body = %s", response.Code, response.Body.String())
			} else {
				origin := decodeObject(t, response)
				deployment, _ := origin["deployment"].(map[string]any)
				if origin["origin"] != "deployment" || origin["running"] != true ||
					deployment["id"] != "dep-1" || deployment["containerId"] != "c-dep-1" {
					t.Errorf("origin = %#v, want the running deployment and its container", origin)
				}
			}
			logView := decodeObject(t, do(t, fixture.api, http.MethodGet, "/api/servers/dep-1/runtime-log", ""))
			deployment, _ := logView["deployment"].(map[string]any)
			lines, _ := logView["lines"].([]any)
			if logView["available"] != true || logView["origin"] != "deployment" ||
				deployment["id"] != "dep-1" || len(lines) != 2 {
				t.Errorf("runtime log = %#v, want the deployment's container output", logView)
			}
			configuration := do(t, fixture.api, http.MethodGet, "/api/servers/dep-1/local-runtime-config", "")
			capability := decodeObject(t, configuration)
			if configuration.Code != http.StatusConflict || capability["code"] != "PLATFORM_CAPABILITY_UNAVAILABLE" ||
				capability["capability"] != "localSupervisor" {
				t.Errorf("local configuration = %d %#v, want the localSupervisor capability error", configuration.Code, capability)
			}
		})
	}
}

func TestServerOriginDiscoveredSourceWithoutOverrides(t *testing.T) {
	for _, mode := range []platform.HostingMode{platform.HostingLocal, platform.HostingGit} {
		t.Run(string(mode), func(t *testing.T) {
			fixture := newAPIFixture(t, true)
			if err := fixture.options.LocalRuntime.Set(t.Context(), "local-1", nil); err != nil {
				t.Fatal(err)
			}
			fixture.configure(func(options *control.Options) {
				options.Hosting.Mode = mode
				if mode == platform.HostingLocal {
					options.Hosting.Capabilities = platform.Capabilities{LocalSupervisor: true}
				}
			})
			response := do(t, fixture.api, http.MethodGet, "/api/servers/local-1/origin", "")
			if response.Code != http.StatusOK {
				t.Fatalf("origin status = %d, want 200; body = %s", response.Code, response.Body.String())
			}
			origin := decodeObject(t, response)
			if origin["origin"] != "source" {
				t.Fatalf("origin = %#v, want the discovered local source", origin)
			}
			if mode == platform.HostingLocal {
				requireError(t, do(t, fixture.api, http.MethodGet, "/api/servers/ghost/origin", ""),
					http.StatusNotFound, "Unknown MCP server")
			}
		})
	}
}
