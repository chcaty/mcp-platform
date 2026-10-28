package registry

import (
	"context"
	"errors"
	"log/slog"
	"net/url"

	"github.com/mcp-platform/contracts"
	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
)

// Load registers (or reloads) every server in the platform config.
func (r *Registry) Load(ctx context.Context, config *contracts.PlatformConfig) error {
	if config == nil {
		return nil
	}
	for id, server := range config.MCPServers {
		if _, err := r.Reload(ctx, id, server); err != nil {
			slog.Warn("gateway route registration failed", "server", id, "error", err)
		}
	}
	return nil
}

// Reload (re)connects one route and refreshes its capabilities.
func (r *Registry) Reload(ctx context.Context, id string, config contracts.McpServerConfig) (*mcpstate.ServerSnapshot, error) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, errors.New("Gateway registry is closed")
	}
	r.reloads.Add(1)
	r.mu.Unlock()
	defer r.reloads.Done()
	unlock, err := r.lockRoute(ctx, id)
	if err != nil {
		return nil, err
	}
	defer unlock()
	r.mu.RLock()
	closed := r.closed
	r.mu.RUnlock()
	if closed {
		return nil, errors.New("Gateway registry is closed")
	}
	return r.reloadRoute(ctx, id, config)
}

// reloadRoute requires the route gate. It also serves timer callbacks that
// acquired the gate before reading the stored configuration.
func (r *Registry) reloadRoute(ctx context.Context, id string, config contracts.McpServerConfig) (*mcpstate.ServerSnapshot, error) {
	config = mcpstate.CloneConfig(config)
	r.cancelReconnect(id)
	r.closeEntry(id)

	gatewayURL := joinURL(r.options.GatewayBaseURL, "/mcp/"+url.PathEscape(id))
	entry := &registryEntry{snapshot: mcpstate.ServerSnapshot{
		ID:                            id,
		Config:                        config,
		Status:                        mcpstate.ServerError,
		Tools:                         []mcpclient.Tool{},
		Resources:                     []mcpclient.Resource{},
		ResourceTemplates:             []mcpclient.ResourceTemplate{},
		Prompts:                       []mcpclient.Prompt{},
		GatewayURL:                    gatewayURL,
		GatewayAuthenticationRequired: r.options.BearerToken != "",
	}}
	if !config.Enabled {
		entry.snapshot.Status = mcpstate.ServerDisabled
		r.store(entry)
		return r.finish(entry), nil
	}
	if config.Transport != "http" {
		entry.snapshot.Error = "Gateway accepts HTTP MCP endpoints; local processes must be exposed by Runtime Agent"
		r.store(entry)
		return r.finish(entry), nil
	}

	client, err := r.connect(ctx, gatewayURL, r.options.BearerToken)
	if err != nil {
		entry.snapshot.Error = err.Error()
		r.store(entry)
		// The Gateway owns the downstream connection and may still be between
		// its own reconnect attempts, so re-probe on a backoff rather than
		// caching `error` until the next unrelated config change.
		r.scheduleReconnect(id)
		return r.finish(entry), nil
	}

	entry.client = client
	capabilities := client.Capabilities()

	tools := mcpclient.ListResult[mcpclient.Tool]{Items: []mcpclient.Tool{}}
	if client.SupportsTools() {
		tools, err = client.ListTools(ctx)
		if err != nil {
			slog.Warn("tools/list failed", "server", id, "error", err)
		}
	}
	resources := mcpclient.ListResult[mcpclient.Resource]{Items: []mcpclient.Resource{}}
	if client.SupportsResources() {
		resources, err = client.ListResources(ctx)
		if err != nil {
			slog.Warn("resources/list failed", "server", id, "error", err)
		}
	}
	templates := mcpclient.ListResult[mcpclient.ResourceTemplate]{Items: []mcpclient.ResourceTemplate{}}
	if client.SupportsResources() {
		templates, err = client.ListResourceTemplates(ctx)
		if err != nil {
			slog.Warn("resources/templates/list failed", "server", id, "error", err)
		}
	}
	prompts := mcpclient.ListResult[mcpclient.Prompt]{Items: []mcpclient.Prompt{}}
	if client.SupportsPrompts() {
		prompts, err = client.ListPrompts(ctx)
		if err != nil {
			slog.Warn("prompts/list failed", "server", id, "error", err)
		}
	}

	entry.snapshot.Tools = mcpstate.DownstreamCapabilityTools(tools.Items)
	entry.snapshot.Resources = resources.Items
	entry.snapshot.ResourceTemplates = templates.Items
	entry.snapshot.Prompts = prompts.Items
	entry.snapshot.Protocol = buildDiagnostics(client, capabilities, tools.Cache, resources.Cache, prompts.Cache)
	entry.snapshot.Status = mcpstate.ServerConnected
	entry.snapshot.Error = ""

	r.mu.Lock()
	delete(r.attempts, id)
	r.mu.Unlock()

	r.store(entry)
	return r.finish(entry), nil
}

// Remove forgets one route and closes its client.
func (r *Registry) Remove(ctx context.Context, id string) error {
	unlock, err := r.lockRoute(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	r.cancelReconnect(id)
	r.closeEntry(id)
	r.mu.Lock()
	delete(r.entries, id)
	delete(r.attempts, id)
	delete(r.generations, id)
	r.mu.Unlock()
	r.notify()
	return nil
}

// CloseAll closes every client and cancels every pending re-probe.
func (r *Registry) CloseAll(ctx context.Context) error {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.reloads.Wait()
	r.mu.Lock()
	ids := make([]string, 0, len(r.entries))
	for id := range r.entries {
		ids = append(ids, id)
	}
	r.mu.Unlock()

	for _, id := range ids {
		unlock, err := r.lockRoute(ctx, id)
		if err != nil {
			return err
		}
		r.cancelReconnect(id)
		r.closeEntry(id)
		unlock()
	}
	r.mu.Lock()
	r.attempts = make(map[string]int)
	r.generations = make(map[string]uint64)
	r.mu.Unlock()
	return nil
}
