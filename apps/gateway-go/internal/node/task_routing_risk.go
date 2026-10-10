package node

import (
	"log/slog"
	"sort"
	"strings"

	"github.com/mcp-platform/contracts"
)

// replicaRoutingRisk returns, sorted, the ids of servers that publish more than
// one replica while task ownership is not shared across Gateway replicas.
//
// New tokens carry a signed replica ID and route independently of the store.
// Tokens issued before replica pinning still need the creating Gateway's row.
// A per-process store also cannot provide cluster-wide task load accounting.
//
// A single-replica server is not at risk: its only connection is the one that
// owns the task, so the unpinned path still lands correctly.
func replicaRoutingRisk(servers map[string]contracts.RouteServerEntry, storeShared bool) []string {
	if storeShared {
		return nil
	}
	var risky []string
	for id, server := range servers {
		if len(server.Pods) > 1 {
			risky = append(risky, id)
		}
	}
	if len(risky) == 0 {
		return nil
	}
	sort.Strings(risky)
	return risky
}

// replicaRoutingRiskToReport returns the offending servers the first time a given
// set is seen, and nil while that set stays the same — so a snapshot that keeps
// arriving unchanged does not repeat the same warning.
func (n *Node) replicaRoutingRiskToReport(servers map[string]contracts.RouteServerEntry) []string {
	risky := replicaRoutingRisk(servers, n.tasks != nil && n.tasks.Shared())
	signature := strings.Join(risky, ",")

	n.mu.Lock()
	previous := n.replicaRiskSignature
	n.replicaRiskSignature = signature
	n.mu.Unlock()

	if signature == "" || signature == previous {
		return nil
	}
	return risky
}

// warnReplicaRoutingRisk reports the risky configuration once per distinct set
// of offending servers.
//
// It is evaluated on every snapshot apply rather than at startup because the
// replica count is not knowable at startup: the Gateway learns which MCPs have
// more than one replica only from the Manager's published route document.
func (n *Node) warnReplicaRoutingRisk(servers map[string]contracts.RouteServerEntry) {
	risky := n.replicaRoutingRiskToReport(servers)
	if risky == nil {
		return
	}
	slog.Warn("multi-replica MCP without a shared task store: legacy task tokens and cluster-wide task accounting need shared storage",
		"servers", risky,
		"detail", "new task tokens include the replica; older tokens rely on stored pod_id and local stores omit other Gateways' task counts; configure DATABASE_URL with GATEWAY_TASK_STORE_ENABLED=true for shared state",
	)
}
