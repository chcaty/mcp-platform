package registry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"

	"github.com/mcp-platform/contracts"
	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
)

// Load registers (or reloads) every server in the platform config.
func (r *Registry) Load(ctx context.Context, config *contracts.PlatformConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if config == nil {
		return nil
	}
	for id, server := range config.MCPServers {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := r.Reload(ctx, id, server); err != nil {
			slog.Warn("gateway route registration failed", "server", id, "error", err)
		}
	}
	return ctx.Err()
}

// Reload (re)connects one route and refreshes its capabilities.
func (r *Registry) Reload(ctx context.Context, id string, config contracts.McpServerConfig) (*mcpstate.ServerSnapshot, error) {
	ctx, done, err := r.beginOperation(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	unlock, err := r.lockRoute(ctx, id)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return r.reloadRoute(ctx, id, config)
}

// reloadRoute requires the route gate. It also serves timer callbacks that
// acquired the gate before reading the stored configuration.
func (r *Registry) reloadRoute(ctx context.Context, id string, config contracts.McpServerConfig) (*mcpstate.ServerSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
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
		if !r.store(entry) {
			return nil, context.Canceled
		}
		return r.finish(entry), nil
	}
	if config.Transport != "http" {
		entry.snapshot.Error = "Gateway accepts HTTP MCP endpoints; local processes must be exposed by Runtime Agent"
		if !r.store(entry) {
			return nil, context.Canceled
		}
		return r.finish(entry), nil
	}

	client, err := r.connect(ctx, gatewayURL, r.options.BearerToken)
	if err != nil {
		if err := r.lifetime.Err(); err != nil {
			return nil, err
		}
		entry.snapshot.Error = err.Error()
		if !r.store(entry) {
			return nil, context.Canceled
		}
		// The Gateway owns the downstream connection and may still be between
		// its own reconnect attempts, so re-probe on a backoff rather than
		// caching `error` until the next unrelated config change.
		r.scheduleReconnect(id)
		return r.finish(entry), nil
	}

	entry.client = client
	stored := false
	defer func() {
		if !stored {
			_ = client.Close()
		}
	}()
	capabilities := client.Capabilities()
	var failures []error

	tools := mcpclient.ListResult[mcpclient.Tool]{Items: []mcpclient.Tool{}}
	if client.SupportsTools() {
		tools, err = client.ListTools(ctx)
		if err != nil {
			slog.Warn("tools/list failed", "server", id, "error", err)
			failures = append(failures, fmt.Errorf("tools/list: %w", err))
		}
	}
	resources := mcpclient.ListResult[mcpclient.Resource]{Items: []mcpclient.Resource{}}
	if client.SupportsResources() {
		resources, err = client.ListResources(ctx)
		if err != nil {
			slog.Warn("resources/list failed", "server", id, "error", err)
			failures = append(failures, fmt.Errorf("resources/list: %w", err))
		}
	}
	templates := mcpclient.ListResult[mcpclient.ResourceTemplate]{Items: []mcpclient.ResourceTemplate{}}
	if client.SupportsResources() {
		templates, err = client.ListResourceTemplates(ctx)
		if err != nil {
			slog.Warn("resources/templates/list failed", "server", id, "error", err)
			failures = append(failures, fmt.Errorf("resources/templates/list: %w", err))
		}
	}
	prompts := mcpclient.ListResult[mcpclient.Prompt]{Items: []mcpclient.Prompt{}}
	if client.SupportsPrompts() {
		prompts, err = client.ListPrompts(ctx)
		if err != nil {
			slog.Warn("prompts/list failed", "server", id, "error", err)
			failures = append(failures, fmt.Errorf("prompts/list: %w", err))
		}
	}
	if err := r.lifetime.Err(); err != nil {
		return nil, err
	}

	entry.snapshot.Tools = mcpstate.DownstreamCapabilityTools(tools.Items)
	entry.snapshot.Resources = resources.Items
	entry.snapshot.ResourceTemplates = templates.Items
	entry.snapshot.Prompts = prompts.Items
	entry.snapshot.Protocol = buildDiagnostics(client, capabilities, tools.Cache, resources.Cache, prompts.Cache)
	entry.snapshot.Status = mcpstate.ServerConnected
	entry.snapshot.Error = ""

	if err := errors.Join(failures...); err != nil {
		entry.snapshot.Status = mcpstate.ServerError
		entry.snapshot.Error = err.Error()
	} else {
		r.mu.Lock()
		delete(r.attempts, id)
		r.mu.Unlock()
	}

	if !r.store(entry) {
		return nil, context.Canceled
	}
	stored = true
	if entry.snapshot.Status == mcpstate.ServerError {
		r.scheduleReconnect(id)
	}
	return r.finish(entry), nil
}

// Remove forgets one route and closes its client.
func (r *Registry) Remove(ctx context.Context, id string) error {
	ctx, done, err := r.beginOperation(ctx)
	if err != nil {
		return err
	}
	defer done()
	unlock, err := r.lockRoute(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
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
