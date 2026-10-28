package node

import (
	"context"
	"fmt"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/gateway/internal/taskstore"
	"github.com/mcp-platform/gateway/internal/tasktoken"
)

func (n *Node) applySnapshot(doc *contracts.RoutesDocument) error {
	return n.applySnapshotContext(context.Background(), doc)
}

func (n *Node) applySnapshotContext(ctx context.Context, doc *contracts.RoutesDocument) error {
	if err := n.snapshotGate.Acquire(ctx, 1); err != nil {
		return err
	}
	defer n.snapshotGate.Release(1)
	if err := ctx.Err(); err != nil {
		return err
	}
	n.mu.Lock()
	n.applyingSnapshot = true
	n.mu.Unlock()
	defer func() { n.mu.Lock(); n.applyingSnapshot = false; n.mu.Unlock() }()
	detached, err := cloneDocument(doc)
	if err != nil {
		return fmt.Errorf("clone route document: %w", err)
	}
	candidate := &Node{cfg: n.cfg, jwks: n.jwks}
	if err := candidate.buildAuthenticator(&detached.ClaimMapping); err != nil {
		return fmt.Errorf("snapshot claim mapping is unusable: %w", err)
	}
	staged := n.reg.Fork()
	published := false
	defer func() {
		if !published {
			n.discardCandidate(staged)
		}
	}()
	previous := n.reg.List()
	if err := n.reconcilerFor(staged).reconcile(ctx, detached.Servers); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := n.publishGeneration(n.newGeneration(staged, detached, candidate.authenticator)); err != nil {
		return err
	}
	published = true
	n.applyTopologyEffects(ctx, previous, detached)
	doc = detached

	// A multi-replica MCP whose task ownership is not shared cannot route a poll
	// back to the owning replica. Report it here, where the replica counts are
	// finally known.
	n.warnReplicaRoutingRisk(doc.Servers)

	// Refresh the cached task backlog after the topology settled: admission reads
	// it per call, and one count per snapshot is affordable where one per request
	// is not.
	loadCtx, cancelLoads := context.WithTimeout(ctx, maintenanceBudget)
	defer cancelLoads()
	n.refreshTaskLoads(loadCtx)
	// Same cadence, different consumer: admission sizes against the per-server
	// backlog, while replica selection spreads against the per-replica one.
	n.refreshPodLoads(loadCtx)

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

func (n *Node) taskStore() taskstore.Store {
	return n.tasks
}

func (n *Node) taskTokenCodec() *tasktoken.Codec {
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

func (n *Node) reconcilerFor(reg *registry.Registry) routeReconciler {
	timeout := n.cfg.ConnectTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	// Task/orphan writes occur only after publication, never during preparation.
	return routeReconciler{registry: reg, concurrency: 4, routeTimeout: timeout + 30*time.Second}
}
func (n *Node) applyTopologyEffects(ctx context.Context, previous []registry.ServerSnapshot, doc *contracts.RoutesDocument) {
	effects := routeReconciler{registry: n.reg, tasks: n.tasks, onMissing: n.markTaskOrphan}
	for _, old := range previous {
		if _, present := doc.Servers[old.ID]; !present {
			n.markTaskOrphan(old.ID)
			continue
		}
		effects.failTasksOnDepartedPods(ctx, old.ID, podIDs(&old), podIDs(n.reg.Get(old.ID)))
	}
}
