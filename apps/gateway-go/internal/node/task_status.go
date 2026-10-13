package node

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/routing"
	"github.com/mcp-platform/gateway/internal/store"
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
func (n *Node) recordTaskStatus(ctx context.Context, ts store.TaskStore, route routing.TaskRoute, status string, result map[string]any) {
	if ts == nil {
		return
	}
	var storedResult any
	if result != nil {
		storedResult = result
	}
	if err := ts.UpdateStatus(ctx, route.RecordKey(), route.SourceServerID, store.TaskStoreUpdate{
		Status: status,
		Result: storedResult,
	}); err != nil {
		slog.Warn("could not record task status", "server", route.SourceServerID, "task", route.DownstreamTaskID, "error", err)
		return
	}
	n.refreshPodLoads(ctx)
	n.signalTaskChange()
}

// cancelledTaskResult preserves the historical platform response for callers
// without a protocol-version header. It is not the current V2 wire snapshot:
// its lifetime and timestamps reflect platform bookkeeping, so current requests
// must obtain the authoritative get response from the downstream.
func cancelledTaskResult(record *contracts.TaskRecord, route routing.TaskRoute) map[string]any {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result := map[string]any{
		"taskId":        route.DownstreamTaskID,
		"status":        contracts.TaskStatusCancelled,
		"createdAt":     now,
		"lastUpdatedAt": now,
		"ttlMs":         nil,
	}
	if record == nil {
		return result
	}
	if record.CreatedAt != "" {
		result["createdAt"] = record.CreatedAt
	}
	if record.UpdatedAt != "" {
		result["lastUpdatedAt"] = record.UpdatedAt
	} else {
		result["lastUpdatedAt"] = result["createdAt"]
	}
	result["ttlMs"] = recordLifetimeMillis(record)
	return result
}

// recordLifetimeMillis recovers a task record's ttlMs: how long the record was
// allowed to live, as ExpiresAt - CreatedAt. It reports nil (a JSON null, which
// the extension's schema allows) when either timestamp is unusable, and never a
// negative lifetime.
func recordLifetimeMillis(record *contracts.TaskRecord) any {
	createdMs, createdOK := contracts.ParseTimestampMillis(record.CreatedAt)
	expiresMs, expiresOK := contracts.ParseTimestampMillis(record.ExpiresAt)
	if !createdOK || !expiresOK {
		return nil
	}
	if expiresMs <= createdMs {
		return int64(0)
	}
	return expiresMs - createdMs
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
