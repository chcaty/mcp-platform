package node

import (
	"context"
	"log/slog"
	"reflect"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/mcpmeta"
	"github.com/mcp-platform/gateway/internal/taskstore"
	"github.com/mcp-platform/gateway/internal/tasktoken"
)

// recordTaskStatus writes the observed status of a forwarded task reply into
// the shared store and refreshes the per-replica load view.
//
// Background listener polls skip writes for identical snapshots.
//
// A task that just ended frees capacity, and the replica selector weights the
// cluster-wide per-replica counts this refreshes: waiting for the next snapshot
// to notice would keep steering work away from a replica that is already idle.
// Without a shared store the refresh is skipped (a per-process store only knows
// this replica's tasks, which inFlight already counts).
func (n *Node) recordTaskStatus(ctx context.Context, ts taskstore.Store, route tasktoken.Route, record *contracts.TaskRecord, reply taskResponse) {
	if ts == nil || reply.observedStatus == "" {
		return
	}
	if mcpmeta.IsTaskListenPoll(ctx) && record != nil &&
		contracts.NormalizeTaskStatus(record.Status) == reply.observedStatus &&
		reflect.DeepEqual(record.Result, reply.value) {
		return
	}
	if err := ts.UpdateStatus(ctx, route.RecordKey(), route.SourceServerID, taskstore.Update{
		Status: reply.observedStatus,
		Result: reply.value,
	}); err != nil {
		slog.Warn("could not record task status", "server", route.SourceServerID, "task", route.DownstreamTaskID, "error", err)
		return
	}
	n.refreshPodLoads(ctx)
	n.signalTaskChange()
}
