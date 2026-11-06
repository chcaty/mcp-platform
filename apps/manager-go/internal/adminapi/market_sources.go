package adminapi

import (
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/control"
	"github.com/mcp-platform/manager/internal/market"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
)

func (api *API) marketRuntimeSources(deployments []contracts.Deployment, matches func(string, contracts.McpServerConfig) bool) []market.Source {
	sources := []market.Source{}
	managed := map[string][]contracts.McpServerConfig{}
	for _, deployment := range deployments {
		configs := control.DeploymentServerConfigs(&deployment)
		ids, confirmed := []string{}, []string{}
		for _, item := range configs {
			ids = append(ids, item.ID)
			managed[item.ID] = append(managed[item.ID], item.Config)
			if matches(item.ID, item.Config) {
				confirmed = append(confirmed, item.ID)
			}
		}
		owner := deployment.RepoID
		if owner == "" {
			owner = deployment.ID
		}
		mcpID := deployment.McpID
		if mcpID == "" {
			mcpID = deployment.ID
		}
		state := "starting"
		switch deployment.State {
		case contracts.DeploymentError, contracts.DeploymentUnhealthy:
			state = "error"
		case contracts.DeploymentStopped:
			state = "stopped"
		}
		sources = append(sources, market.Source{ID: mcpID, Owner: owner, DisplayName: mcpID,
			Origin: contracts.MarketOrigin{Type: "deployment", RepoID: deployment.RepoID, McpID: deployment.McpID, DeploymentID: deployment.ID},
			State:  state, ServiceIDs: ids, ConfirmedServiceIDs: confirmed,
			Instance: &contracts.MarketInstance{ID: deployment.ID, State: deployment.State, Commit: deployment.ManifestCommit, ImageDigest: deployment.Digest, ServiceIDs: ids},
		})
	}
	if host := api.plane.LocalSources(); host != nil {
		configs := host.Configs()
		for id, source := range host.Sources() {
			state := "starting"
			if host.ServiceError(id) != nil {
				state = "error"
			}
			confirmed := []string{}
			if config, ok := configs[id]; ok {
				managed[id] = append(managed[id], config)
				if matches(id, config) {
					confirmed = append(confirmed, id)
				}
			}
			sources = append(sources, market.Source{ID: source.ID, Owner: filepath.Clean(source.Directory), DisplayName: source.DisplayName, Metadata: source.Metadata,
				Origin: contracts.MarketOrigin{Type: "local", McpID: source.ID}, State: state, ServiceIDs: []string{id}, ConfirmedServiceIDs: confirmed,
			})
		}
	}
	for id, config := range api.apiPlatformConfig().MCPServers {
		if config.Transport != "http" {
			continue
		}
		generated := false
		for _, target := range managed[id] {
			if marketSameTarget(config, target) {
				generated = true
				break
			}
		}
		if generated {
			continue
		}
		state := "discovered"
		if !config.Enabled {
			state = "disabled"
		}
		confirmed := []string{}
		if matches(id, config) {
			confirmed = append(confirmed, id)
		}
		sources = append(sources, market.Source{ID: id, Owner: id, DisplayName: config.DisplayName, Metadata: config.Metadata,
			Origin: contracts.MarketOrigin{Type: "external", McpID: id}, State: state, ServiceIDs: []string{id}, ConfirmedServiceIDs: confirmed,
		})
	}
	return sources
}

func (api *API) marketRegisteredTarget(id string, expected contracts.McpServerConfig) bool {
	if registry := api.plane.Registry(); registry != nil {
		if snapshot, ok := registry.Get(id); ok {
			return marketSameTarget(snapshot.Config, expected)
		}
	}
	return false
}

func marketSameTarget(left, right contracts.McpServerConfig) bool {
	return left.Transport == "http" && right.Transport == "http" && left.URL != "" && left.URL == right.URL
}

// A stopped instance or failed local process may have no live registry entry.
// Its explicit source identity still permits opening the existing diagnostic
// page. This fallback never overrides a registry record for a different target
// and never promotes a stale connected observation to a live one.
func (api *API) confirmMarketCatalogRoutes(sources []market.Source) {
	catalog := api.plane.ServiceCatalog()
	if catalog == nil {
		return
	}
	config := api.apiPlatformConfig()
	for index := range sources {
		source := &sources[index]
		for _, id := range source.ServiceIDs {
			if slices.Contains(source.ConfirmedServiceIDs, id) {
				continue
			}
			if registry := api.plane.Registry(); registry != nil {
				if _, exists := registry.Get(id); exists {
					continue
				}
			}
			entry := catalog.Get(id)
			if entry == nil || entry.ObservedState == contracts.ObservedConnected {
				continue
			}
			for _, origin := range entry.Origins {
				matched := false
				switch source.Origin.Type {
				case "deployment":
					matched = origin.Type == "deployment" && origin.DeploymentID == source.Origin.DeploymentID
				case "repository":
					matched = origin.Type == "repository" && origin.RepoID == source.Origin.RepoID && origin.McpID == source.ID
				case "local":
					matched = origin.Type == "local" && origin.Directory != "" && filepath.Clean(origin.Directory) == source.Owner
				case "external":
					expected, exists := config.MCPServers[id]
					matched = exists && origin.Type == "external" && origin.Target != "" && origin.Target == expected.URL
				}
				if matched {
					source.ConfirmedServiceIDs = append(source.ConfirmedServiceIDs, id)
					break
				}
			}
		}
	}
}

func (api *API) marketObservations() []contracts.McpServiceCatalogEntry {
	observations := map[string]contracts.McpServiceCatalogEntry{}
	if catalog := api.plane.ServiceCatalog(); catalog != nil {
		for _, entry := range catalog.List() {
			// A persisted catalog observation alone does not prove a live
			// connection. Only the current registry may supply capabilities.
			entry.Capabilities = nil
			if entry.ObservedState == contracts.ObservedConnected {
				entry.ObservedState = contracts.ObservedDiscovered
			}
			observations[entry.ID] = entry
		}
	}
	if registry := api.plane.Registry(); registry != nil {
		for _, snapshot := range registry.List() {
			entry := observations[snapshot.ID]
			// A cached descriptor set may belong to a previous target using this
			// route ID. Failed reconnection does not establish that provenance.
			entry.Capabilities = nil
			entry.ID = snapshot.ID
			entry.DisplayName = snapshot.Config.DisplayName
			switch snapshot.Status {
			case mcpstate.ServerConnected:
				entry.ObservedState = contracts.ObservedConnected
			case mcpstate.ServerDisabled:
				entry.ObservedState = contracts.ObservedDisabled
			default:
				entry.ObservedState = contracts.ObservedError
			}
			if snapshot.Status == mcpstate.ServerConnected {
				caps := &contracts.McpCapabilitySnapshot{Tools: []any{}, Resources: []any{}, Prompts: []any{}}
				for _, tool := range snapshot.Tools {
					caps.Tools = append(caps.Tools, map[string]any{"name": tool.Name, "_meta": tool.Meta})
				}
				for _, resource := range snapshot.Resources {
					caps.Resources = append(caps.Resources, resource.URI)
				}
				for _, prompt := range snapshot.Prompts {
					caps.Prompts = append(caps.Prompts, prompt.Name)
				}
				entry.Capabilities = caps
			}
			observations[entry.ID] = entry
		}
	}
	ids := make([]string, 0, len(observations))
	for id := range observations {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	result := make([]contracts.McpServiceCatalogEntry, 0, len(ids))
	for _, id := range ids {
		result = append(result, observations[id])
	}
	return result
}

// A malformed persisted subdirectory must not turn a public source label into
// a host path. Source URLs, manifests and error messages are never projected.
func marketSubdir(value string) string {
	value = strings.ReplaceAll(value, "\\", "/")
	if len(value) > 512 || strings.HasPrefix(value, "/") || strings.Contains(value, ":") || strings.ContainsFunc(value, unicode.IsControl) || slices.Contains(strings.Split(value, "/"), "..") {
		return ""
	}
	return value
}
