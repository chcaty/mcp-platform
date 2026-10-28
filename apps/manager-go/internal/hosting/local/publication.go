package local

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"

	"github.com/mcp-platform/contracts"
	mcpsource "github.com/mcp-platform/manager/internal/source"
)

// publishState keeps route publication, registry discovery and catalog
// visibility in the same order for progressive and final reconciliation.
func (h *Host) publishState(ctx context.Context, sources map[string]mcpsource.LocalService, configs map[string]contracts.McpServerConfig) error {
	err := h.synchronizeRegistry(ctx, configs)
	if refresh := h.catalogRefresh(); refresh != nil {
		if refreshErr := refresh(); refreshErr != nil {
			err = errors.Join(err, fmt.Errorf("refreshing service catalog: %w", refreshErr))
		}
	}
	if h.onSynced != nil {
		h.onSynced(cloneSourceMap(sources), cloneConfigMap(configs))
	}
	return err
}

// synchronizeRegistry publishes the new snapshot, drops the registrations of
// services that disappeared and registers the ones that appeared.
//
// A service the operator configured by hand always wins: the platform config is
// authoritative for an id it names, so a discovered service with the same id is
// neither registered nor published from here.
func (h *Host) synchronizeRegistry(ctx context.Context, next map[string]contracts.McpServerConfig) error {
	configured := map[string]contracts.McpServerConfig{}
	if h.config != nil {
		if config := h.config.Get(); config != nil {
			configured = config.MCPServers
		}
	}

	var syncErrors []error
	if publish := h.publisher(); publish != nil {
		if err := publish(ctx); err != nil {
			// Discovery through an unapplied route can return the previous
			// child's cached capabilities. Keep registration pending for retry.
			return fmt.Errorf("publishing local routes: %w", err)
		}
	}
	if h.registry == nil {
		return errors.Join(syncErrors...)
	}

	ids := make([]string, 0, len(h.registered))
	for id := range h.registered {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if _, owned := configured[id]; owned {
			// The operator now owns this id. Stop tracking the local entry so
			// removal of that override will register the source again.
			delete(h.registered, id)
			continue
		}
		if _, kept := next[id]; kept {
			continue
		}
		if err := h.registry.Remove(ctx, id); err != nil {
			syncErrors = append(syncErrors, fmt.Errorf("removing local service %s: %w", id, err))
		} else {
			delete(h.registered, id)
		}
	}

	ids = ids[:0]
	for id := range next {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if _, owned := configured[id]; owned {
			// The platform config owns this id; registering the discovered
			// endpoint too would race the operator's own definition.
			continue
		}
		if previous, registered := h.registered[id]; registered &&
			previous.generation == h.generations[id] && reflect.DeepEqual(previous.config, next[id]) {
			continue
		}
		if _, err := h.registry.Reload(ctx, id, next[id]); err != nil {
			syncErrors = append(syncErrors, fmt.Errorf("registering local service %s: %w", id, err))
		} else {
			h.registered[id] = registration{config: next[id], generation: h.generations[id]}
		}
	}
	return errors.Join(syncErrors...)
}
