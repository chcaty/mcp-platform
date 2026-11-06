package control

import (
	"context"
	"errors"
	"sort"

	"github.com/mcp-platform/contracts"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	configstore "github.com/mcp-platform/manager/internal/storage/config"
)

// --- Servers -------------------------------------------------------------

// ListServers returns every registered route as a redacted snapshot, sorted by
// id for a stable API response.
func (p *Plane) ListServers() []mcpstate.ServerSnapshot {
	if p.options.Registry == nil {
		return []mcpstate.ServerSnapshot{}
	}
	snapshots := p.options.Registry.List()
	sort.Slice(snapshots, func(i, j int) bool { return snapshots[i].ID < snapshots[j].ID })
	out := make([]mcpstate.ServerSnapshot, 0, len(snapshots))
	for _, snapshot := range snapshots {
		out = append(out, mcpstate.RedactSnapshot(snapshot))
	}
	return out
}

// GetServer returns one redacted snapshot.
func (p *Plane) GetServer(id string) (*mcpstate.ServerSnapshot, bool) {
	if p.options.Registry == nil {
		return nil, false
	}
	snapshot, ok := p.options.Registry.Get(id)
	if !ok {
		return nil, false
	}
	safe := mcpstate.RedactSnapshot(*snapshot)
	return &safe, true
}

// GetServerRaw returns one unredacted snapshot. It is used internally by the
// publication resolver, which needs the real tool descriptors.
func (p *Plane) GetServerRaw(id string) (*mcpstate.ServerSnapshot, bool) {
	if p.options.Registry == nil {
		return nil, false
	}
	return p.options.Registry.Get(id)
}

// ServerRegistration records the redacted live result and whether a new
// configuration was persisted, for the caller's response and audit entry.
type ServerRegistration struct {
	Snapshot mcpstate.ServerSnapshot
	Created  bool
}

// PutServer saves the desired configuration, publishes it, then probes the
// acknowledged Gateway route. If publication fails the configuration remains
// available for a subsequent unconditional PUT to retry.
func (p *Plane) PutServer(ctx context.Context, id string, config contracts.McpServerConfig, createOnly bool) (ServerRegistration, error) {
	var result ServerRegistration
	store, registry := p.Config(), p.Registry()
	if store == nil || registry == nil {
		return result, errors.New("server registration is unavailable")
	}
	err := p.serverWrites.RunContext(ctx, id, func() error {
		_, existed := store.Get().MCPServers[id]
		save := store.SetServer
		if createOnly {
			save = p.createServerConfig
		}
		if err := save(ctx, id, config); err != nil {
			return err
		}
		if err := p.PublishRoutes(ctx); err != nil {
			return err
		}
		snapshot, err := registry.Reload(ctx, id, config)
		if err != nil {
			return err
		}
		result = ServerRegistration{Snapshot: mcpstate.RedactSnapshot(*snapshot), Created: !existed}
		return nil
	})
	return result, err
}

func (p *Plane) createServerConfig(ctx context.Context, id string, config contracts.McpServerConfig) error {
	if _, live := p.Registry().Get(id); live {
		return configstore.ErrServerExists
	}
	// An instance and its named endpoints can already own the ID while their
	// Gateway connections are being restored or the Pods are still starting.
	if deployments := p.Deployments(); deployments != nil {
		deployment, err := deployments.FindByServerID(ctx, id)
		if err != nil {
			return err
		}
		if deployment != nil {
			return configstore.ErrServerExists
		}
	}
	return p.Config().CreateServer(ctx, id, config)
}

// RemoveServer deregisters a route and drops it from the configuration.
func (p *Plane) RemoveServer(ctx context.Context, id string) error {
	return p.serverWrites.RunContext(ctx, id, func() error {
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
	})
}
