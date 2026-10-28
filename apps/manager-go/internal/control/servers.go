package control

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/gatewaystate"
)

// --- Servers -------------------------------------------------------------

// ListServers returns every registered route as a redacted snapshot, sorted by
// id for a stable API response.
func (p *Plane) ListServers() []gatewaystate.ServerSnapshot {
	if p.options.Registry == nil {
		return []gatewaystate.ServerSnapshot{}
	}
	snapshots := p.options.Registry.List()
	sort.Slice(snapshots, func(i, j int) bool { return snapshots[i].ID < snapshots[j].ID })
	out := make([]gatewaystate.ServerSnapshot, 0, len(snapshots))
	for _, snapshot := range snapshots {
		out = append(out, gatewaystate.SafeSnapshot(snapshot))
	}
	return out
}

// GetServer returns one redacted snapshot.
func (p *Plane) GetServer(id string) (*gatewaystate.ServerSnapshot, bool) {
	if p.options.Registry == nil {
		return nil, false
	}
	snapshot, ok := p.options.Registry.Get(id)
	if !ok {
		return nil, false
	}
	safe := gatewaystate.SafeSnapshot(*snapshot)
	return &safe, true
}

// GetServerRaw returns one unredacted snapshot. It is used internally by the
// publication resolver, which needs the real tool descriptors.
func (p *Plane) GetServerRaw(id string) (*gatewaystate.ServerSnapshot, bool) {
	if p.options.Registry == nil {
		return nil, false
	}
	return p.options.Registry.Get(id)
}

// AddServer validates and registers a new route.
func (p *Plane) AddServer(ctx context.Context, id string, config contracts.McpServerConfig) error {
	if p.options.Config == nil {
		return errors.New("platform configuration is unavailable")
	}
	if _, exists := p.options.Registry.Get(id); exists {
		return fmt.Errorf("MCP server already exists: %s", id)
	}
	if err := p.writeServer(ctx, id, config); err != nil {
		return err
	}
	return p.reload(ctx, id, config)
}

// UpdateServer replaces an existing route's configuration.
func (p *Plane) UpdateServer(ctx context.Context, id string, config contracts.McpServerConfig) error {
	if p.options.Config == nil {
		return errors.New("platform configuration is unavailable")
	}
	if _, exists := p.options.Registry.Get(id); !exists {
		return fmt.Errorf("unknown MCP server: %s", id)
	}
	if err := p.writeServer(ctx, id, config); err != nil {
		return err
	}
	return p.reload(ctx, id, config)
}

// RemoveServer deregisters a route and drops it from the configuration.
func (p *Plane) RemoveServer(ctx context.Context, id string) error {
	if p.options.Config == nil {
		return errors.New("platform configuration is unavailable")
	}
	if err := p.options.Config.DeleteServer(ctx, id); err != nil {
		return err
	}
	if p.options.Registry != nil {
		if err := p.options.Registry.Remove(ctx, id); err != nil {
			return err
		}
	}
	return p.PublishRoutes(ctx)
}

func (p *Plane) writeServer(ctx context.Context, id string, config contracts.McpServerConfig) error {
	if err := p.options.Config.SetServer(ctx, id, config); err != nil {
		return err
	}
	return nil
}

func (p *Plane) reload(ctx context.Context, id string, config contracts.McpServerConfig) error {
	if p.options.Registry == nil {
		return nil
	}
	if _, err := p.options.Registry.Reload(ctx, id, config); err != nil {
		return err
	}
	return p.PublishRoutes(ctx)
}
