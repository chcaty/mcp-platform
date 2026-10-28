package localsources

import (
	"context"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/sourcecatalog"
)

func TestHostSnapshotsDoNotExposeMutableState(t *testing.T) {
	host := &Host{
		sources: map[string]sourcecatalog.DiscoveredSource{
			"sample": {
				ID: "sample",
				Deployment: sourcecatalog.LocalSourceDeployment{
					StartCommand: []string{"python", "server.py"},
					Env:          map[string]string{"MODE": "original"},
					InheritEnv:   []string{"PATH"},
				},
				EnvOverrides: contracts.DeploymentEnvOverrides{"TOKEN": {Kind: "literal", Value: "original"}},
			},
		},
		configs: map[string]contracts.McpServerConfig{
			"sample": {
				Headers:        map[string]string{"X-Test": "original"},
				Args:           []string{"original"},
				Env:            map[string]string{"MODE": "original"},
				Authentication: &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "original"},
			},
		},
	}

	sources := host.Sources()
	source := sources["sample"]
	source.Deployment.StartCommand[0] = "changed"
	source.Deployment.Env["MODE"] = "changed"
	source.Deployment.InheritEnv[0] = "changed"
	source.EnvOverrides["TOKEN"] = contracts.DeploymentEnvOverride{Kind: "literal", Value: "changed"}
	delete(sources, "sample")
	gotSource := host.Sources()["sample"]
	if gotSource.Deployment.StartCommand[0] != "python" || gotSource.Deployment.Env["MODE"] != "original" ||
		gotSource.Deployment.InheritEnv[0] != "PATH" || gotSource.EnvOverrides["TOKEN"].Value != "original" {
		t.Fatalf("Sources() leaked mutable state: %+v", gotSource)
	}

	configs := host.Configs()
	config := configs["sample"]
	config.Headers["X-Test"] = "changed"
	config.Args[0] = "changed"
	config.Env["MODE"] = "changed"
	config.Authentication.SecretRef = "changed"
	delete(configs, "sample")
	gotConfig := host.Configs()["sample"]
	if gotConfig.Headers["X-Test"] != "original" || gotConfig.Args[0] != "original" ||
		gotConfig.Env["MODE"] != "original" || gotConfig.Authentication.SecretRef != "original" {
		t.Fatalf("Configs() leaked mutable state: %+v", gotConfig)
	}
}

func TestHostSyncCallbackCannotMutatePublishedState(t *testing.T) {
	sources := map[string]sourcecatalog.DiscoveredSource{
		"sample": {ID: "sample", Deployment: sourcecatalog.LocalSourceDeployment{Env: map[string]string{"MODE": "original"}}},
	}
	configs := map[string]contracts.McpServerConfig{
		"sample": {Headers: map[string]string{"X-Test": "original"}},
	}
	host := &Host{onSynced: func(receivedSources map[string]sourcecatalog.DiscoveredSource, receivedConfigs map[string]contracts.McpServerConfig) {
		receivedSources["sample"].Deployment.Env["MODE"] = "changed"
		receivedConfigs["sample"].Headers["X-Test"] = "changed"
		delete(receivedSources, "sample")
		delete(receivedConfigs, "sample")
	}}
	if err := host.publishState(context.Background(), sources, configs); err != nil {
		t.Fatalf("publishState() error = %v", err)
	}
	if sources["sample"].Deployment.Env["MODE"] != "original" || configs["sample"].Headers["X-Test"] != "original" {
		t.Fatal("OnSynced mutated the published source or config")
	}
}
