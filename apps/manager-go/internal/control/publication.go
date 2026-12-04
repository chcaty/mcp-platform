package control

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/configvalue"
	gatewaypublish "github.com/mcp-platform/manager/internal/gateway/publish"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	"github.com/mcp-platform/manager/internal/toolpublication"
)

// PublicationSource exposes only the registry state needed to resolve a draft.
func (p *Plane) PublicationSource(id string) (*toolpublication.SourceSnapshot, bool) {
	snapshot, _ := p.GetServerRaw(id)
	return SnapshotForPublication(snapshot)
}

// SnapshotForPublication projects the immutable snapshot selected for a draft tool.
func SnapshotForPublication(snapshot *mcpstate.ServerSnapshot) (*toolpublication.SourceSnapshot, bool) {
	if snapshot == nil {
		return nil, false
	}
	return &toolpublication.SourceSnapshot{
		ID: snapshot.ID, Connected: snapshot.Status == mcpstate.ServerConnected, Tools: snapshot.Tools,
	}, true
}

// --- Routes --------------------------------------------------------------

// PublishRoutes recomputes the data-plane document from the current
// configuration, deployments and active publications, publishes it to the
// Gateway, and waits for the Gateway to acknowledge the revision so the caller
// can answer a mutation with the routes actually live.
func (p *Plane) PublishRoutes(ctx context.Context) error {
	return p.publishRoutes(ctx, true)
}

// publishRoutesWithoutWaiting publishes the same document but does not block on
// the Gateway acknowledging it. Startup uses this so the HTTP listener is never
// held hostage by a data plane that is not running (the apply timeout is
// seconds long, and a Manager that has not bound its port cannot serve the
// Console or health checks at all).
func (p *Plane) publishRoutesWithoutWaiting(ctx context.Context) error {
	return p.publishRoutes(ctx, false)
}

// ConfigRoutes projects the platform configuration onto Gateway route entries.
//
// It mirrors currentGatewayRoutes() in the removed apps/manager/src/main.ts: `enabled` alone
// decides routability, `expose` is published as configured (the Gateway is what
// hides a non-exposed server from callers), and the credentials travel with the
// route so the data plane has something to present to a protected MCP.
func ConfigRoutes(config *contracts.PlatformConfig) map[string]contracts.RouteServerEntry {
	servers := map[string]contracts.RouteServerEntry{}
	if config == nil {
		return servers
	}
	for id, server := range config.MCPServers {
		if !server.Enabled {
			continue
		}
		// `downstreamAuth[id]` is the Console-managed override; the source
		// manifest's own `authentication` is the fallback. Dropping either one
		// leaves the Gateway sending nothing and the downstream answering 401.
		authentication := server.Authentication
		if override, ok := config.DownstreamAuth[id]; ok && override != nil {
			authentication = override
		}
		servers[id] = contracts.RouteServerEntry{
			DisplayName:    configvalue.FirstNonEmpty(server.DisplayName, id),
			URL:            server.URL,
			Transport:      server.Transport,
			Expose:         server.Expose,
			Headers:        server.Headers,
			Authentication: authentication,
		}
	}
	return servers
}

func (p *Plane) publishRoutes(ctx context.Context, wait bool) error {
	return p.publishRoutesFromState(ctx, wait, true)
}

// Startup publishes loaded policy and addresses before any remote probe. Normal
// publication refreshes replicas; the initial document must not wait on them.
func (p *Plane) publishRoutesFromState(ctx context.Context, wait, refreshPods bool) error {
	if p.options.Gateway == nil {
		return nil
	}
	config := p.currentConfig()
	if config == nil {
		config = &contracts.PlatformConfig{MCPServers: map[string]contracts.McpServerConfig{}}
	}

	deployments := []contracts.Deployment{}
	if p.options.Deployments != nil {
		// Refresh replicas before reading, so every publish carries current Pod
		// addresses and draining flags. The manager throttles this internally
		// (replica topology does not change between two publishes a moment apart),
		// and a runtime hiccup must not fail the publish: the last observed set
		// still serves, and the next publish retries.
		if refreshPods {
			if err := p.options.Deployments.RefreshPods(ctx); err != nil {
				slog.Warn("[gateway-control] replica refresh failed, publishing the last observed set", "error", err)
			}
		}
		loaded, err := p.options.Deployments.List(ctx)
		if err != nil {
			return fmt.Errorf("list deployments for route publication: %w", err)
		}
		deployments = loaded
	}

	// Precedence, lowest to highest: a supervised local source, the platform
	// configuration, then a deployment. The platform configuration deliberately
	// wins over a discovered source: an id the operator configured by hand is
	// authoritative, and letting the discovered endpoint override it would make
	// the Console's own edit look ineffective.
	servers := map[string]contracts.RouteServerEntry{}
	if p.options.LocalSources != nil {
		servers = p.options.LocalSources.Routes()
	}
	for id, entry := range ConfigRoutes(config) {
		servers[id] = entry
	}
	for id, entry := range gatewaypublish.DeploymentRoutes(deployments, p.options.AutoscalingDefaults) {
		servers[id] = entry
	}
	// Console credentials belong to the selected service, regardless of whether
	// its address comes from configuration, a local process or a deployment.
	// Apply them after resolving source precedence so no hosted route drops them.
	for id, authentication := range config.DownstreamAuth {
		if entry, ok := servers[id]; ok && authentication != nil {
			entry.Authentication = authentication
			servers[id] = entry
		}
	}

	publications := map[string]contracts.RouteToolPublication{}
	if p.options.Publications != nil {
		publications = p.options.Publications.ActiveRoutes()
	}

	document := gatewaypublish.CreateRoutesDocument(config.AccessGrants, config.ClaimMapping, servers, publications)
	if err := p.options.Gateway.Publish(ctx, document); err != nil {
		return err
	}
	if snapshot := p.options.Gateway.Current(); snapshot != nil {
		p.mu.Lock()
		p.revision = snapshot.Revision
		p.mu.Unlock()
		if wait && p.options.Registry != nil {
			if err := p.options.Registry.WaitForRevision(ctx, snapshot.Revision, 0); err != nil {
				return fmt.Errorf("gateway did not acknowledge published revision %d: %w", snapshot.Revision, err)
			}
		}
	}
	return nil
}

// Reconcile refreshes the observed state of every deployment and the unified
// service catalog, then republishes routes when anything changed.
//
// Serialised: the local source loop and the Gateway-registry change sync both
// call it, and its steps write shared state.
func (p *Plane) Reconcile(ctx context.Context) error {
	p.reconcileMu.Lock()
	defer p.reconcileMu.Unlock()

	var observationErr error
	if p.options.Deployments != nil {
		observationErr = p.options.Deployments.Reconcile(ctx)
	}
	// Still publish from the last available state. Report each failure so the
	// catalog worker retries even when publishing that state succeeds.
	return errors.Join(observationErr, p.RefreshCatalog(ctx), p.PublishRoutes(ctx))
}

// RefreshPodsAndRepublish re-reads the replica topology and republishes the route
// snapshot when it changed.
//
// It is the Manager's half of the Gateway's topology tick: a replica that left
// must stop receiving work, and one that appeared must start. The refresh is
// forced because the caller exists precisely to observe a change no publish
// triggered.
func (p *Plane) RefreshPodsAndRepublish(ctx context.Context) (bool, error) {
	if p.options.Deployments == nil {
		return false, nil
	}
	p.reconcileMu.Lock()
	defer p.reconcileMu.Unlock()
	changed, err := p.options.Deployments.RefreshPodsForced(ctx)
	if err != nil {
		// A refresh may already have persisted a subset before it failed.
		p.topologyPending = true
		return false, err
	}
	if !changed && !p.topologyPending {
		return false, nil
	}
	err = p.publishRoutesFromState(ctx, true, false)
	p.topologyPending = err != nil
	return true, err
}
