package node

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/registry"
)

// routeRegistry is the topology boundary required by snapshot reconciliation.
type routeRegistry interface {
	Reload(context.Context, string, registry.RouteConfig) error
	Get(string) *registry.ServerSnapshot
	List() []registry.ServerSnapshot
	Remove(string)
}

type departedTaskStore interface {
	FailTasksOnPods(context.Context, []string, string) (int, error)
}

// routeReconciler owns topology changes and departed-replica task cleanup.
// It does not know about HTTP, identity, process startup, or Node's locks.
type routeReconciler struct {
	registry     routeRegistry
	tasks        departedTaskStore
	onMissing    func(string)
	concurrency  int
	routeTimeout time.Duration
}

func (r routeReconciler) reconcile(ctx context.Context, servers map[string]contracts.RouteServerEntry) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Reconcile servers.
	nextIDs := make(map[string]bool)
	for id := range servers {
		nextIDs[id] = true
	}
	workers := max(1, min(r.concurrency, len(servers)))
	jobs := make(chan string)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for id := range jobs {
				r.reconcileRoute(ctx, id, servers[id])
			}
		})
	}
dispatch:
	for id := range servers {
		select {
		case jobs <- id:
		case <-ctx.Done():
			break dispatch
		}
	}
	close(jobs)
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}

	// Remove servers no longer in the snapshot.
	for _, snap := range r.registry.List() {
		if !nextIDs[snap.ID] {
			if r.onMissing != nil {
				r.onMissing(snap.ID)
			}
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
	// Remember which replicas existed before the reload: a replica that left
	// takes its tasks with it, because a task lives in that process's memory.
	previousPods := podIDs(r.registry.Get(id))
	if err := r.registry.Reload(ctx, id, routeCfg); err != nil {
		slog.Warn("failed to reload server", "server", id, "error", err)
	}
	r.failTasksOnDepartedPods(ctx, id, previousPods, podIDs(r.registry.Get(id)))
}

// podIDs lists the replica ids a snapshot publishes.
func podIDs(snapshot *registry.ServerSnapshot) []string {
	if snapshot == nil {
		return nil
	}
	ids := make([]string, 0, len(snapshot.Pods))
	for _, pod := range snapshot.Pods {
		if pod.PodID != "" {
			ids = append(ids, pod.PodID)
		}
	}
	return ids
}

// failTasksOnDepartedPods closes out the tasks of replicas that left a server's
// snapshot.
//
// A replica's task state lives in its process memory, so once the Manager stops
// publishing a Pod nothing can ever finish that Pod's tasks. Leaving the rows
// `working` would strand every caller polling them *and* keep inflating the
// autoscaler's backlog, which is the one way a scale-down could feed a
// scale-up. A replica that is merely `draining` is still published, so this only
// fires when it is really gone (mirrors forgetDepartedPods in node.ts).
func (r routeReconciler) failTasksOnDepartedPods(ctx context.Context, serverID string, previous, current []string) {
	tasks := r.tasks
	if tasks == nil || len(previous) == 0 {
		return
	}
	present := make(map[string]bool, len(current))
	for _, podID := range current {
		present[podID] = true
	}
	var departed []string
	for _, podID := range previous {
		if !present[podID] {
			departed = append(departed, podID)
		}
	}
	if len(departed) == 0 {
		return
	}
	count, err := tasks.FailTasksOnPods(ctx, departed, "MCP replica left the route snapshot")
	if err != nil {
		slog.Warn("failing tasks of departed replicas failed", "server", serverID, "error", err)
		return
	}
	if count > 0 {
		slog.Info("failed tasks of departed replicas", "server", serverID, "pods", departed, "count", count)
	}
}
