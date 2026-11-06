package node

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/registry"
	"golang.org/x/sync/errgroup"
)

// routeRegistry is the topology boundary required by snapshot reconciliation.
type routeRegistry interface {
	Reload(context.Context, string, registry.RouteConfig) error
	Get(string) *registry.ServerSnapshot
	List() []registry.ServerSnapshot
	Remove(string)
}

// routeReconciler prepares routing changes in an unpublished registry.
type routeReconciler struct {
	registry     routeRegistry
	concurrency  int
	routeTimeout time.Duration
}

func (r routeReconciler) reconcile(ctx context.Context, servers map[string]contracts.RouteServerEntry) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	group, work := errgroup.WithContext(ctx)
	group.SetLimit(max(1, r.concurrency))
	for id, entry := range servers {
		if ctx.Err() != nil {
			break
		}
		group.Go(func() error {
			if err := work.Err(); err != nil {
				return err
			}
			r.reconcileRoute(work, id, entry)
			return work.Err()
		})
	}
	if err := group.Wait(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}

	// Remove servers no longer in the snapshot.
	for _, snap := range r.registry.List() {
		if _, present := servers[snap.ID]; !present {
			if remover, ok := r.registry.(interface{ RemoveContext(context.Context, string) }); ok {
				remover.RemoveContext(ctx, snap.ID)
			} else {
				r.registry.Remove(snap.ID)
			}
		}
	}
	return r.verifyRoutes(servers)
}

// verifyRoutes distinguishes an applied but unreachable route from an abandoned
// reload that left the old configuration intact. Only the former can be ACKed.
func (r routeReconciler) verifyRoutes(servers map[string]contracts.RouteServerEntry) error {
	for id, entry := range servers {
		current := r.registry.Get(id)
		if current == nil || !reflect.DeepEqual(current.Config, routeConfig(entry)) {
			return fmt.Errorf("route %s has not applied the desired configuration", id)
		}
	}
	return nil
}

func routeConfig(entry contracts.RouteServerEntry) registry.RouteConfig {
	return registry.RouteConfig{
		DisplayName:        entry.DisplayName,
		URL:                entry.URL,
		Pods:               entry.Pods,
		Transport:          entry.Transport,
		Expose:             entry.Expose,
		Headers:            entry.Headers,
		Authentication:     entry.Authentication,
		CapabilityRevision: entry.CapabilityRevision,
		Autoscaling:        entry.Autoscaling,
		Enabled:            true,
	}
}

func (r routeReconciler) reconcileRoute(ctx context.Context, id string, entry contracts.RouteServerEntry) {
	if r.routeTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.routeTimeout)
		defer cancel()
	}
	routeCfg := routeConfig(entry)
	// A stable, fully connected route needs no repeated discovery. Failed
	// routes or replicas are retried even when the document revision is unchanged.
	previous := r.registry.Get(id)
	if previous != nil && previous.Status == registry.StatusConnected && reflect.DeepEqual(previous.Config, routeCfg) {
		healthy := true
		for _, pod := range previous.Pods {
			if !pod.Status.Alive() {
				healthy = false
				break
			}
		}
		if healthy {
			return
		}
	}
	if err := r.registry.Reload(ctx, id, routeCfg); err != nil {
		slog.Warn("failed to reload server", "server", id, "error", err)
	}
}
