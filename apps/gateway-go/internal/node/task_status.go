package node

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/mcp-platform/gateway/internal/taskstore"
	"github.com/mcp-platform/gateway/internal/tasktoken"
)

// recordTaskStatus writes the observed status of a forwarded task reply into
// the shared store and refreshes the per-replica load view.
//
// A non-nil result must be a get snapshot. Nil records a status transition
// without inventing a downstream snapshot from a statusless acknowledgement.
//
// A task that just ended frees capacity, and the replica selector weights the
// cluster-wide per-replica counts this refreshes: waiting for the next snapshot
// to notice would keep steering work away from a replica that is already idle.
// Without a shared store the refresh is skipped (a per-process store only knows
// this replica's tasks, which inFlight already counts).
func (n *Node) recordTaskStatus(ctx context.Context, ts taskstore.Store, route tasktoken.Route, status string, result map[string]any) {
	if ts == nil {
		return
	}
	var storedResult any
	if result != nil {
		storedResult = result
	}
	if err := ts.UpdateStatus(ctx, route.RecordKey(), route.SourceServerID, taskstore.Update{
		Status: status,
		Result: storedResult,
	}); err != nil {
		slog.Warn("could not record task status", "server", route.SourceServerID, "task", route.DownstreamTaskID, "error", err)
		return
	}
	n.refreshPodLoads(ctx)
	n.signalTaskChange()
}

// sweepTaskOrphans fails tasks of servers that stayed absent from snapshots.
func (n *Node) sweepTaskOrphans(ctx context.Context) {
	ts := n.taskStore()
	if ts == nil || n.cfg.TaskOrphanGrace <= 0 {
		return
	}

	n.mu.Lock()
	orphans := make(map[string]time.Time, len(n.taskOrphans))
	for id, t := range n.taskOrphans {
		orphans[id] = t
	}
	n.mu.Unlock()

	now := time.Now()
	for id, missingSince := range orphans {
		// Republished? Clear the orphan mark.
		if n.reg.Get(id) != nil {
			n.mu.Lock()
			delete(n.taskOrphans, id)
			n.mu.Unlock()
			continue
		}
		if now.Sub(missingSince) < n.cfg.TaskOrphanGrace {
			continue
		}
		failed, err := ts.FailTasksForServer(ctx, id,
			fmt.Sprintf("MCP server %s is no longer deployed", id))
		if err != nil {
			slog.Warn("failed to close out orphan tasks", "server", id, "error", err)
			continue
		}
		n.mu.Lock()
		delete(n.taskOrphans, id)
		n.mu.Unlock()
		if failed > 0 {
			slog.Warn("marked orphan tasks failed", "server", id, "count", failed,
				"grace_ms", n.cfg.TaskOrphanGrace.Milliseconds())
		}
	}
}
