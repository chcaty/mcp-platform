package node

import (
	"context"
	"fmt"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/routing"
	"github.com/mcp-platform/gateway/internal/store"
)

func (n *Node) applySnapshot(doc *contracts.RoutesDocument) error {
	return n.applySnapshotContext(context.Background(), doc)
}

func (n *Node) applySnapshotContext(ctx context.Context, doc *contracts.RoutesDocument) error {
	n.mu.Lock()
	// A rejected claim mapping must not silently become the default: the
	// previous authenticator stays in place, so a Manager publishing a broken
	// mapping degrades to the last known-good identity rules instead of to
	// "authenticated with no groups and no roles".
	if err := n.buildAuthenticator(&doc.ClaimMapping); err != nil {
		n.mu.Unlock()
		return fmt.Errorf("snapshot claim mapping is unusable: %w", err)
	}
	n.document = doc
	n.mu.Unlock()

	routeReconciler{registry: n.reg, tasks: n.tasks, onMissing: n.markTaskOrphan}.reconcile(ctx, doc.Servers)

	// A multi-replica MCP whose task ownership is not shared cannot route a poll
	// back to the owning replica. Report it here, where the replica counts are
	// finally known.
	n.warnReplicaRoutingRisk(doc.Servers)

	// Refresh the cached task backlog after the topology settled: admission reads
	// it per call, and one count per snapshot is affordable where one per request
	// is not.
	n.refreshTaskLoads(ctx)
	// Same cadence, different consumer: admission sizes against the per-server
	// backlog, while replica selection spreads against the per-replica one.
	n.refreshPodLoads(ctx)

	// A new snapshot can add replicas (an HPA just scaled out) or change a
	// server's autoscaling target, either of which opens capacity for callers that
	// are currently waiting — including when there is no task store, which is why
	// this is not folded into the refresh above. Mirrors the pump after the
	// snapshot is applied in node.ts.
	n.pumpAdmission()
	return nil
}

func (n *Node) getGrants() []contracts.AccessGrant {
	n.mu.RLock()
	defer n.mu.RUnlock()
	if n.document == nil {
		return nil
	}
	return n.document.Grants
}

func (n *Node) taskStore() store.TaskStore {
	return n.tasks
}

func (n *Node) taskTokenCodec() *routing.TokenCodec {
	return n.taskTokens
}

func (n *Node) getPublications() map[string]contracts.RouteToolPublication {
	n.mu.RLock()
	defer n.mu.RUnlock()
	if n.document == nil {
		return nil
	}
	return n.document.Publications
}

// markTaskOrphan records the grace period without resetting an existing deadline.
func (n *Node) markTaskOrphan(serverID string) {
	if n.tasks == nil || n.cfg.TaskOrphanGrace <= 0 {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, exists := n.taskOrphans[serverID]; !exists {
		n.taskOrphans[serverID] = time.Now()
	}
}
