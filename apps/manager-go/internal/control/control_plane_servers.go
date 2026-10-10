package control

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/mcp-platform/contracts"
)

// --- Servers -------------------------------------------------------------

// ListServers returns every registered route as a redacted snapshot, sorted by
// id for a stable API response.
func (p *ControlPlane) ListServers() []ServerSnapshot {
	if p.options.Registry == nil {
		return []ServerSnapshot{}
	}
	snapshots := p.options.Registry.List()
	sort.Slice(snapshots, func(i, j int) bool { return snapshots[i].ID < snapshots[j].ID })
	out := make([]ServerSnapshot, 0, len(snapshots))
	for _, snapshot := range snapshots {
		out = append(out, SafeSnapshot(snapshot))
	}
	return out
}

// GetServer returns one redacted snapshot.
func (p *ControlPlane) GetServer(id string) (*ServerSnapshot, bool) {
	if p.options.Registry == nil {
		return nil, false
	}
	snapshot, ok := p.options.Registry.Get(id)
	if !ok {
		return nil, false
	}
	safe := SafeSnapshot(*snapshot)
	return &safe, true
}

// GetServerRaw returns one unredacted snapshot. It is used internally by the
// publication resolver, which needs the real tool descriptors.
func (p *ControlPlane) GetServerRaw(id string) (*ServerSnapshot, bool) {
	if p.options.Registry == nil {
		return nil, false
	}
	return p.options.Registry.Get(id)
}

// AddServer validates and registers a new route.
func (p *ControlPlane) AddServer(ctx context.Context, id string, config contracts.McpServerConfig) error {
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
func (p *ControlPlane) UpdateServer(ctx context.Context, id string, config contracts.McpServerConfig) error {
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
func (p *ControlPlane) RemoveServer(ctx context.Context, id string) error {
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

func (p *ControlPlane) writeServer(ctx context.Context, id string, config contracts.McpServerConfig) error {
	if err := p.options.Config.SetServer(ctx, id, config); err != nil {
		return err
	}
	return nil
}

func (p *ControlPlane) reload(ctx context.Context, id string, config contracts.McpServerConfig) error {
	if p.options.Registry == nil {
		return nil
	}
	if _, err := p.options.Registry.Reload(ctx, id, config); err != nil {
		return err
	}
	return p.PublishRoutes(ctx)
}
