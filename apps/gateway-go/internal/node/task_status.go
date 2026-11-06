package node

import (
	"context"
	"log/slog"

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
