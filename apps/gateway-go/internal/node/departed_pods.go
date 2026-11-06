package node

import (
	"context"
	"log/slog"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/gateway/internal/routetarget"
)

// failTasksOnDepartedPods closes out the tasks of replicas that left a server's
// snapshot.
//
// A replica's task state lives in its process memory, so once the Manager stops
// publishing a Pod nothing can ever finish that Pod's tasks. Leaving the rows
// `working` would strand every caller polling them *and* keep inflating the
// autoscaler's backlog, which is the one way a scale-down could feed a
// scale-up. A replica that is merely `draining` is still published, so this only
// fires when it is really gone.
func (n *Node) failTasksOnDepartedPods(ctx context.Context, serverID string, previous []registry.PodConnection, current []contracts.RoutePodEntry, departedAt time.Time) {
	present := make(map[string]bool, len(current))
	for _, pod := range current {
		present[pod.PodID] = true
		delete(n.pendingPodSweeps, routetarget.Replica{ServerID: serverID, PodID: pod.PodID})
	}
	var departed []string
	for _, pod := range previous {
		if pod.PodID != "" && !present[pod.PodID] {
			departed = append(departed, pod.PodID)
		}
	}
	if len(departed) == 0 {
		return
	}
	if err := n.failReplicaTasks(ctx, serverID, departed, departedAt); err != nil {
		if n.pendingPodSweeps == nil {
			n.pendingPodSweeps = make(map[routetarget.Replica]podSweepRetry)
		}
		for _, podID := range departed {
			if len(n.pendingPodSweeps) >= maxPendingPodSweeps {
				slog.Warn("departed replica cleanup retry limit reached", "server", serverID)
				break
			}
			n.pendingPodSweeps[routetarget.Replica{ServerID: serverID, PodID: podID}] = podSweepRetry{departedAt: departedAt, remaining: podSweepRetries}
		}
		slog.Warn("could not clean up tasks for departed replicas", "server", serverID, "error", err)
	}
}

const (
	maxPendingPodSweeps = 1024
	podSweepRetries     = 3
)

type podSweepRetry struct {
	departedAt time.Time
	remaining  int
}

func (n *Node) failReplicaTasks(ctx context.Context, serverID string, pods []string, departedAt time.Time) error {
	count, err := n.tasks.FailTasksOnPods(ctx, serverID, pods, departedAt, "MCP replica left the route snapshot")
	if err == nil && count > 0 {
		slog.Info("failed tasks of departed replicas", "server", serverID, "pods", pods, "count", count)
	}
	return err
}

func (n *Node) retryPodSweeps(ctx context.Context) {
	for replica, retry := range n.pendingPodSweeps {
		if ctx.Err() != nil {
			return
		}
		err := n.failReplicaTasks(ctx, replica.ServerID, []string{replica.PodID}, retry.departedAt)
		if err != nil && retry.remaining > 1 {
			retry.remaining--
			n.pendingPodSweeps[replica] = retry
			continue
		}
		if err != nil {
			slog.Warn("departed replica task cleanup retries exhausted", "server", replica.ServerID, "pod", replica.PodID, "error", err)
		}
		delete(n.pendingPodSweeps, replica)
	}
}
