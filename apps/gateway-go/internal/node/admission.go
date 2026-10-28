package node

import (
	"context"
	"log/slog"
	"time"

	"github.com/mcp-platform/gateway/internal/admission"
	"github.com/mcp-platform/gateway/internal/registry"
)

// Admit decides whether one call may proceed, and probes the server's capacity
// and live load first.
//
// It satisfies gateway.AdmissionPort. It mirrors `admitCall`/`admissionProbe` in
// node.ts:
//
//   - capacity is the per-replica ceiling times the replicas that may take new
//     work. A server that publishes no Pods counts as one replica (the single
//     connection through `url`), and a server with no usable connection reports
//     no capacity at all — admission then stays out of the way and the honest
//     answer is the downstream "not connected" error, not a fabricated
//     "saturated 0/0";
//   - in-flight work is the shared task backlog plus this node's live
//     reservations, which is the only part the store cannot see. The controller
//     adds the reservations it still holds itself.
func (n *Node) Admit(ctx context.Context, serverID string, kind admission.Kind) (*admission.Verdict, error) {
	capacity, inFlight := n.admissionProbe(serverID)
	verdict := n.admissionCtrl.AdmitWithProbe(ctx, serverID, kind, capacity, inFlight, func() (int, int) { return n.admissionProbe(serverID) })
	if verdict.Release != nil {
		// Releasing a slot is the only event that reliably frees one on a
		// second-scale timescale — neither the shared task backlog nor the route
		// snapshot has to change for it — so the release also re-runs the decision
		// for callers that are waiting. Without it the wait budget always runs out
		// to a rejection. Mirrors `beginSyncCall`'s pumpAdmission in node.ts.
		release := verdict.Release
		verdict.Release = func() {
			release()
			n.pumpAdmission()
		}
	}
	return verdict, nil
}

// pumpAdmission re-runs the admission decision for queued callers, using the same
// probe a new call would use. Mirrors `pumpAdmission` in the removed apps/gateway/src/node.ts.
func (n *Node) pumpAdmission() {
	n.admissionCtrl.Pump(n.admissionProbe)
}

// admissionProbe reports what admission needs to know about one server.
func (n *Node) admissionProbe(serverID string) (capacity, inFlight int) {
	replicas := len(n.reg.RoutablePods(serverID))
	if replicas == 0 && n.reg.Connected(serverID) {
		// The single-URL connection is one replica, matching how /metrics counts
		// it and how the Node Gateway reports it.
		replicas = 1
	}
	ceiling := n.admissionCtrl.CeilingFor(n.reg.AutoscalingTarget(serverID))
	capacity = admission.Capacity(ceiling, replicas)

	// Every replica counts, including one that is draining or terminating: its
	// work is still in flight, so it still occupies the server.
	inFlight = n.totalInFlight(serverID) + n.taskLoadFor(serverID)
	return capacity, inFlight
}

// selectPod reserves a slot on one replica of a server (P2C).
//
// Task-creating calls are pinned so the follow-up poll returns to the replica
// that holds the task's state; a task needs a shared store to be routable at all,
// so without one the pin is skipped and the call uses the default connection.
func (n *Node) selectPod(serverID string) string {
	if n.tasks == nil && !n.cfg.SpreadStatelessCalls {
		return ""
	}
	return n.reg.SelectPod(serverID)
}

// releasePod returns a reserved replica slot.
func (n *Node) releasePod(serverID, podID string) {
	n.reg.ReleasePod(serverID, podID)
	n.pumpAdmission()
}

// refreshTaskLoads re-reads the per-server task backlog admission sizes itself
// against.
//
// A failed read keeps the previous map instead of clearing it: dropping to
// all-zero would admit a burst of calls into a server that is already saturated,
// which is the exact failure admission exists to prevent.
func (n *Node) refreshTaskLoads(ctx context.Context) {
	n.loadMu.Lock()
	defer n.loadMu.Unlock()
	if n.tasks == nil {
		return
	}
	counts, err := n.tasks.CountActiveByServer(ctx)
	if err != nil {
		n.mu.Lock()
		n.taskLoadError = err.Error()
		n.mu.Unlock()
		slog.Warn("admission: task backlog read failed; keeping the previous counts", "error", err)
		return
	}
	n.mu.Lock()
	n.serverLoads = counts
	n.taskLoadUpdatedAt = time.Now()
	n.taskLoadError = ""
	n.mu.Unlock()

	// The shared counts just moved, which is exactly when a waiting caller may now
	// fit: a task reaching a terminal state frees its slot, and scaling out is not
	// required for that. Mirrors the pump after the task-count refresh in node.ts.
	n.pumpAdmission()
}

// taskLoadFor returns the cached task backlog of one server.
func (n *Node) taskLoadFor(serverID string) int {
	n = n.root()
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.serverLoads[serverID]
}

// refreshPodLoads re-reads the per-replica task counts the replica selector
// weights, and hands them to the registry. Mirrors refreshPodLoads in
// the removed apps/gateway/src/node.ts.
//
// Same "stale beats blank" rule as the per-server read above: a failed query
// keeps the previous map, because zeroing it would send the next burst at
// whichever replica happens to come first — the imbalance these counts exist to
// prevent.
//
// Without a shared store the read is skipped entirely: a per-process store only
// knows the tasks this replica created, which is exactly the view inFlight
// already carries, so counting it again would double-count without adding
// information.
func (n *Node) refreshPodLoads(ctx context.Context) {
	n.podLoadMu.Lock()
	defer n.podLoadMu.Unlock()
	if n.tasks == nil || !n.tasks.Shared() {
		return
	}
	counts, err := n.tasks.CountActiveByPod(ctx)
	if err != nil {
		slog.Warn("replica selection: per-replica task read failed; keeping the previous counts", "error", err)
		return
	}
	byPod := make(map[string]int64, len(counts))
	for podID, count := range counts {
		byPod[podID] = int64(count)
	}
	// Requests queued under retired generations still need current task loads.
	root := n.root()
	root.mu.RLock()
	registries := []*registry.Registry{root.reg}
	for generation := range root.generations {
		registries = append(registries, generation.view.reg)
	}
	root.mu.RUnlock()
	for _, reg := range registries {
		reg.SetSharedPodLoads(byPod)
	}
}
