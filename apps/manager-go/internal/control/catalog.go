package control

import (
	"context"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/configvalue"
	gatewaypublish "github.com/mcp-platform/manager/internal/gateway/publish"
	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	"github.com/mcp-platform/manager/internal/servicecatalog"
)

// RefreshCatalog rebuilds the unified service catalog from every *desired*
// source, mirroring `refreshingServiceCatalog` in the removed apps/manager/src/main.ts.
//
// The candidates are what the platform has been asked to run — configured
// servers, repository-catalogued MCPs and deployments. The Gateway's live route
// list is an *observation*: it says which candidate is connected and what
// capabilities it exposed. Treating the route list as the candidate source (as
// this used to) hides every service that is configured but not connected or not
// yet built, and reports an operator-disabled service as desired-enabled.
func (p *Plane) RefreshCatalog(ctx context.Context) error {
	if p.options.ServiceCatalog == nil {
		return nil
	}
	candidates := make([]servicecatalog.Candidate, 0)
	seen := map[string]bool{}
	observations := map[string]catalogObservation{}
	localFailures := map[string]bool{}

	deployments := []contracts.Deployment{}
	if p.options.Deployments != nil {
		loaded, err := p.options.Deployments.List(ctx)
		if err != nil {
			slog.Warn("service catalog: listing deployments failed", "error", err)
		} else {
			deployments = loaded
		}
	}

	// A deployment records its own HTTP endpoint in mcpServers too. The
	// deployment record is authoritative, so counting the generated config as an
	// external owner would report a false source conflict for every healthy
	// managed service.
	managedTargets := map[string]string{}
	for index := range deployments {
		deployment := &deployments[index]
		if deployment.InternalURL == "" {
			continue
		}
		for _, item := range DeploymentServerConfigs(deployment) {
			if item.Config.Transport == "http" {
				managedTargets[item.ID] = item.Config.URL
			}
		}
	}

	for index := range deployments {
		deployment := &deployments[index]
		for _, id := range gatewaypublish.DeploymentServerIDs(deployment) {
			if seen[id] {
				continue
			}
			seen[id] = true
			candidates = append(candidates, servicecatalog.Candidate{
				ID:          id,
				DisplayName: configvalue.FirstNonEmpty(deployment.McpID, id),
				Origins: []contracts.McpServiceOrigin{{
					Type:         "deployment",
					DeploymentID: deployment.ID,
					RepoID:       deployment.RepoID,
					McpID:        deployment.McpID,
					Image:        deployment.Image,
				}},
				// A stopped deployment is an operator's explicit intent to keep it
				// down; every other state means "should be running".
				DesiredState:  desiredStateForDeployment(deployment.State),
				ObservedState: observedStateForDeployment(deployment.State),
				Error:         deployment.Error,
			})
		}
	}

	if p.options.Config != nil {
		config := p.options.Config.Get()
		if config != nil {
			for id, server := range config.MCPServers {
				if seen[id] {
					continue
				}
				if server.Transport == "http" && managedTargets[id] == server.URL {
					continue
				}
				seen[id] = true
				candidates = append(candidates, servicecatalog.Candidate{
					ID:            id,
					DisplayName:   configvalue.FirstNonEmpty(server.DisplayName, id),
					Origins:       []contracts.McpServiceOrigin{{Type: "external", Transport: server.Transport, Target: catalogExternalTarget(server)}},
					DesiredState:  desiredStateForEnabled(server.Enabled),
					ObservedState: observedStateForMCPConfig(server.Enabled),
				})
			}
		}
	}

	// Locally discovered source MCPs: the source host knows which ones it is
	// actually supervising, so a source whose process failed to start is not
	// reported as an available service.
	if p.options.LocalSources != nil {
		localSources := p.options.LocalSources.Sources()
		localConfigs := p.options.LocalSources.Configs()
		for id, source := range localSources {
			if seen[id] {
				continue
			}
			seen[id] = true
			observed := contracts.ObservedStarting
			serviceError := ""
			if config, ok := localConfigs[id]; ok && config.URL != "" {
				observed = contracts.ObservedConnected
			}
			if err := p.options.LocalSources.ServiceError(id); err != nil {
				observed = contracts.ObservedError
				serviceError = err.Error()
				localFailures[id] = true
			}
			candidates = append(candidates, servicecatalog.Candidate{
				ID:          id,
				DisplayName: configvalue.FirstNonEmpty(source.DisplayName, id),
				Origins: []contracts.McpServiceOrigin{{
					Type:         "local",
					Directory:    source.Directory,
					ManifestPath: source.ManifestPath,
				}},
				DesiredState:  contracts.DesiredEnabled,
				ObservedState: observed,
				Error:         serviceError,
			})
		}
	}

	// Repository-catalogued MCPs: a scanned mcp.yaml is a desired source in its
	// own right ("cataloged"), before anything was built or deployed. Without it
	// a repository that was synced but never built is invisible in the Console.
	if p.options.Catalog != nil {
		if entries, err := p.options.Catalog.Entries(ctx); err != nil {
			slog.Warn("service catalog: listing repositories failed", "error", err)
		} else {
			for _, repository := range entries {
				for _, mcp := range repository.Mcps {
					for _, service := range catalogMcpServices(mcp) {
						if seen[service.id] {
							continue
						}
						seen[service.id] = true
						candidates = append(candidates, servicecatalog.Candidate{
							ID:          service.id,
							DisplayName: service.displayName,
							Origins: []contracts.McpServiceOrigin{{
								Type:   "repository",
								RepoID: mcp.RepoID,
								McpID:  mcp.ID,
								Subdir: mcp.Subdir,
								Commit: mcp.Commit,
							}},
							DesiredState:  contracts.DesiredCataloged,
							ObservedState: contracts.ObservedDiscovered,
						})
					}
				}
			}
		}
	}

	// The Gateway's live routes are observations. A route with no desired source
	// still has to be reported (the platform is routing to it), so it becomes a
	// candidate with an unknown origin.
	if p.options.Registry != nil {
		for _, snapshot := range p.options.Registry.List() {
			observed := catalogObservation{
				ObservedState: observedStateFor(snapshot.Status),
				Error:         snapshot.Error,
			}
			if len(snapshot.Tools) > 0 || len(snapshot.Resources) > 0 || len(snapshot.Prompts) > 0 {
				observed.Capabilities = &contracts.McpCapabilitySnapshot{
					CapturedAt: time.Now().UTC().Format(time.RFC3339),
					Tools:      toolNames(snapshot.Tools),
					Resources:  resourceURIs(snapshot.Resources),
					Prompts:    promptNames(snapshot.Prompts),
				}
			}
			if seen[snapshot.ID] {
				observations[snapshot.ID] = observed
				continue
			}
			seen[snapshot.ID] = true
			observations[snapshot.ID] = observed
			candidates = append(candidates, servicecatalog.Candidate{
				ID:            snapshot.ID,
				DisplayName:   configvalue.FirstNonEmpty(snapshot.Config.DisplayName, snapshot.ID),
				Origins:       []contracts.McpServiceOrigin{{Type: "unknown"}},
				DesiredState:  contracts.DesiredEnabled,
				ObservedState: observed.ObservedState,
				Error:         observed.Error,
			})
		}
	}

	// Attach the observations to their candidates, so a configured-but-unbuilt
	// service keeps desired "cataloged" while reporting what the Gateway sees.
	for index := range candidates {
		observation, ok := observations[candidates[index].ID]
		if !ok {
			continue
		}
		// A retained child can still be connected while its desired local
		// configuration is invalid. Preserve the actionable configuration error
		// and keep the live capabilities independently.
		if !localFailures[candidates[index].ID] {
			candidates[index].ObservedState = observation.ObservedState
			if observation.Error != "" {
				candidates[index].Error = observation.Error
			}
		}
		if observation.Capabilities != nil {
			candidates[index].Capabilities = observation.Capabilities
		}
	}

	sort.Slice(candidates, func(i, j int) bool { return candidates[i].ID < candidates[j].ID })
	return p.options.ServiceCatalog.Reconcile(ctx, candidates)
}

// catalogObservation is what the Gateway reports about one service id.
type catalogObservation struct {
	ObservedState contracts.McpServiceObservedState
	Error         string
	Capabilities  *contracts.McpCapabilitySnapshot
}

// desiredStateForDeployment maps a deployment state onto the operator intent.
func desiredStateForDeployment(state contracts.DeploymentState) contracts.McpServiceDesiredState {
	if state == contracts.DeploymentStopped {
		return contracts.DesiredDisabled
	}
	return contracts.DesiredEnabled
}

// desiredStateForEnabled maps a configured server's enabled flag.
func desiredStateForEnabled(enabled bool) contracts.McpServiceDesiredState {
	if enabled {
		return contracts.DesiredEnabled
	}
	return contracts.DesiredDisabled
}

// observedStateForMCPConfig is what a configured server is observed as before
// the Gateway reports anything: discovered when enabled, disabled otherwise.
func observedStateForMCPConfig(enabled bool) contracts.McpServiceObservedState {
	if enabled {
		return contracts.ObservedDiscovered
	}
	return contracts.ObservedDisabled
}

// catalogMcpService is one service a scanned MCP declares.
type catalogMcpService struct {
	id          string
	displayName string
}

// catalogMcpServices expands an MCP into the services it declares: one per
// endpoint for a multi-endpoint manifest, otherwise the MCP itself.
func catalogMcpServices(mcp contracts.CatalogMcp) []catalogMcpService {
	if len(mcp.Endpoints) == 0 {
		return []catalogMcpService{{id: mcp.ID, displayName: configvalue.FirstNonEmpty(mcp.DisplayName, mcp.ID)}}
	}
	services := make([]catalogMcpService, 0, len(mcp.Endpoints))
	for _, endpoint := range mcp.Endpoints {
		services = append(services, catalogMcpService{
			id:          endpoint.ID,
			displayName: configvalue.FirstNonEmpty(endpoint.DisplayName, endpoint.ID),
		})
	}
	return services
}

// catalogExternalTarget describes where an external server points, for the
// Console's origin column.
func catalogExternalTarget(server contracts.McpServerConfig) string {
	if server.Transport == "http" {
		return server.URL
	}
	return strings.TrimSpace(server.Command)
}

func observedStateFor(status mcpstate.ServerStatus) contracts.McpServiceObservedState {
	switch status {
	case mcpstate.ServerConnected:
		return contracts.ObservedConnected
	case mcpstate.ServerError:
		return contracts.ObservedError
	case mcpstate.ServerDisabled:
		return contracts.ObservedDisabled
	default:
		return contracts.ObservedDiscovered
	}
}

func observedStateForDeployment(state contracts.DeploymentState) contracts.McpServiceObservedState {
	switch state {
	case contracts.DeploymentHealthy:
		return contracts.ObservedConnected
	case contracts.DeploymentStarting:
		return contracts.ObservedStarting
	case contracts.DeploymentError:
		return contracts.ObservedError
	case contracts.DeploymentStopped:
		return contracts.ObservedStopped
	default:
		return contracts.ObservedDiscovered
	}
}

func toolNames(tools []mcpclient.Tool) []any {
	out := make([]any, 0, len(tools))
	for _, tool := range tools {
		out = append(out, tool.Name)
	}
	return out
}

func resourceURIs(resources []mcpclient.Resource) []any {
	out := make([]any, 0, len(resources))
	for _, resource := range resources {
		out = append(out, resource.URI)
	}
	return out
}

func promptNames(prompts []mcpclient.Prompt) []any {
	out := make([]any, 0, len(prompts))
	for _, prompt := range prompts {
		out = append(out, prompt.Name)
	}
	return out
}
