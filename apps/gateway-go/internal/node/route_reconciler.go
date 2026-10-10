package node

import (
	"context"
	"log/slog"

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
	registry  routeRegistry
	tasks     departedTaskStore
	onMissing func(string)
}

func (r routeReconciler) reconcile(ctx context.Context, servers map[string]contracts.RouteServerEntry) {
	// Reconcile servers.
	nextIDs := make(map[string]bool)
	for id, entry := range servers {
		nextIDs[id] = true
		routeCfg := registry.RouteConfig{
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
		// Remember which replicas existed before the reload: a replica that left
		// takes its tasks with it, because a task lives in that process's memory.
		previousPods := podIDs(r.registry.Get(id))
		if err := r.registry.Reload(ctx, id, routeCfg); err != nil {
			slog.Warn("failed to reload server", "server", id, "error", err)
		}
		r.failTasksOnDepartedPods(ctx, id, previousPods, podIDs(r.registry.Get(id)))
	}

	// Remove servers no longer in the snapshot.
	for _, snap := range r.registry.List() {
		if !nextIDs[snap.ID] {
			if r.onMissing != nil {
				r.onMissing(snap.ID)
			}
			r.registry.Remove(snap.ID)
		}
	}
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
