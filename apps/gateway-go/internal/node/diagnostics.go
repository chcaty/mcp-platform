package node

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/mcp-platform/gateway/internal/metrics"
	"github.com/mcp-platform/gateway/internal/registry"
)

// serveLiveness reports process liveness: it answers as long as the process can
// serve at all. It deliberately does not consult the route snapshot.
func (n *Node) serveLiveness(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

// serveReadiness reports whether a route snapshot has been applied. A replica
// that cannot route yet must stay out of a Service's endpoints, so this is 503
// until the first snapshot arrives. A draining replica is 503 as well: it is
// still serving, but it must leave Endpoints before its listener closes.
func (n *Node) serveReadiness(w http.ResponseWriter, _ *http.Request) {
	n.mu.RLock()
	draining := n.draining
	hasDoc := n.document != nil
	n.mu.RUnlock()
	if draining {
		writeJSON(w, 503, map[string]string{"status": "draining", "reason": "shutdown in progress"})
		return
	}
	if hasDoc && !n.authorizationStale(time.Now()) {
		writeJSON(w, 200, map[string]string{"status": "ready"})
		return
	}
	reason := "no route snapshot"
	if hasDoc {
		reason = "applied authorization policy is stale"
	}
	writeJSON(w, 503, map[string]string{"status": "not-ready", "reason": reason})
}

// serveControlStatus exposes the applied snapshot revision to the Manager. It is
// guarded by the manager token when one is configured.
func (n *Node) serveControlStatus(w http.ResponseWriter, r *http.Request) {
	if n.cfg.ManagerToken != "" {
		if r.Header.Get("Authorization") != "Bearer "+n.cfg.ManagerToken {
			writeJSON(w, 401, map[string]string{"error": "Invalid control-plane credential"})
			return
		}
	}
	n.mu.RLock()
	applying, updated, loadError := n.applyingSnapshot, n.taskLoadUpdatedAt, n.taskLoadError
	cleanup := map[string]any{"backlog": n.taskCleanupBacklog, "error": n.taskCleanupError}
	if !n.taskCleanupUpdatedAt.IsZero() {
		cleanup["lastSuccess"] = n.taskCleanupUpdatedAt.Format(time.RFC3339Nano)
	}
	n.mu.RUnlock()
	routes := make(map[string]any)
	for _, route := range n.reg.List() {
		routes[route.ID] = map[string]any{"status": route.Status, "error": route.Error}
	}
	state := map[string]any{"revision": n.controlClient.CurrentRevision(), "appliedRevision": n.controlClient.CurrentRevision(), "desiredRevision": n.controlClient.DesiredRevision(), "applying": applying, "routes": routes}
	if contact := n.controlClient.LastSuccessfulContact(); !contact.IsZero() {
		state["lastSuccessfulContact"] = contact.Format(time.RFC3339Nano)
	}
	state["authorizationMaxStaleMs"] = n.cfg.AuthorizationMaxStale.Milliseconds()
	state["authorizationStale"] = n.authorizationStale(time.Now())
	if confirmed := n.controlClient.AppliedPolicyConfirmedAt(); !confirmed.IsZero() {
		state["appliedPolicyConfirmedAt"] = confirmed.Format(time.RFC3339Nano)
	}
	if n.tasks != nil {
		load := map[string]any{"error": loadError, "available": !updated.IsZero()}
		if !updated.IsZero() {
			load["ageSeconds"] = max(0, time.Since(updated).Seconds())
		}
		state["taskLoad"] = load
		state["taskCleanup"] = cleanup
	}
	writeJSON(w, 200, state)
}

func (n *Node) serveToolMetrics(w http.ResponseWriter, r *http.Request) {
	if n.cfg.ManagerToken == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Gateway control credential is not configured"})
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+n.cfg.ManagerToken {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid control-plane credential"})
		return
	}
	series, recent := n.root().toolMetrics.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": true, "prometheusEnabled": n.cfg.MetricsEnabled,
		"series": series, "recent": recent, "calls": n.root().toolMetrics.RecentCalls(),
	})
}

// serveMetricsEndpoint serves the Prometheus exposition, but only when metrics
// are enabled: the endpoint exposes server ids and task counts, so it stays
// closed unless a deployment opts in.
func (n *Node) serveMetricsEndpoint(w http.ResponseWriter, r *http.Request) {
	if !n.cfg.MetricsEnabled {
		writeJSON(w, 404, map[string]string{"error": "Not found"})
		return
	}
	n.serveMetrics(r.Context(), w)
}

func (n *Node) serveMetrics(ctx context.Context, w http.ResponseWriter) {
	servers := n.reg.List()
	var serverMetrics []metrics.ServerMetrics
	for _, snap := range servers {
		if !snap.Config.Expose {
			continue
		}
		readyPods := 0
		drainingPods := 0
		for _, pod := range snap.Pods {
			switch pod.Status {
			case "ready", "":
				readyPods++
			case "draining":
				drainingPods++
			}
		}
		// A route that publishes no pods is a single-replica route served
		// through one URL, so it still counts as one ready replica; reporting
		// zero would make a legacy MCP look permanently scaled to nothing.
		if len(snap.Pods) == 0 && snap.Status == registry.StatusConnected {
			readyPods = 1
		}
		serverMetrics = append(serverMetrics, metrics.ServerMetrics{
			ServerID:     snap.ID,
			ReadyPods:    readyPods,
			DrainingPods: drainingPods,
			Connected:    snap.Status == registry.StatusConnected,
		})
	}

	// Active-task counts come from the shared store rather than local memory: a
	// scrape may land on any replica, and the autoscaler must not see a smaller
	// backlog just because it hit an idle one. A failed read leaves the series
	// out entirely (TaskCountsAvailable false) instead of reporting zero.
	tasks := n.taskStore()
	var activeTasks []metrics.TaskCount
	countsAvailable := true
	if tasks == nil {
		countsAvailable = false
	} else {
		queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		counts, err := tasks.CountActiveByServer(queryCtx)
		cancel()
		if err != nil {
			slog.Warn("task count for /metrics failed", "error", err)
			countsAvailable = false
		} else {
			activeTasks = make([]metrics.TaskCount, 0, len(counts))
			for serverID, value := range counts {
				activeTasks = append(activeTasks, metrics.TaskCount{ServerID: serverID, Value: value})
			}
		}
	}

	input := &metrics.Input{
		Servers:             serverMetrics,
		ActiveTasks:         activeTasks,
		TaskStoreEnabled:    tasks != nil,
		TaskCountsAvailable: countsAvailable,
		Revision:            fmt.Sprintf("%d", n.controlClient.CurrentRevision()),
		TaskListen: &metrics.TaskListenMetrics{
			Active:     n.root().taskListenActive.Load(),
			Reads:      n.root().taskListenReads.Load(),
			ReadErrors: n.root().taskListenReadErrors.Load(),
			Rejected:   n.root().taskListenRejected.Load(),
		},
	}
	// The admission series appear only while admission control is enabled, so a
	// dashboard can tell "off" from "observing" (which admits but counts) from
	// "enforcing" without a separate enabled gauge.
	if n.admissionCtrl.Enabled() {
		counters := n.admissionCtrl.Counters()
		input.Admission = &metrics.AdmissionMetrics{
			Mode:        string(counters.Mode),
			Rejected:    counters.Rejected,
			WouldReject: counters.WouldReject,
			Waiting:     counters.Waiting,
			Held:        counters.Held,
		}
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprint(w, metrics.Render(input))
	fmt.Fprint(w, n.root().toolMetrics.Render())
	if tasks != nil {
		n.mu.RLock()
		updated, loadError := n.taskLoadUpdatedAt, n.taskLoadError
		n.mu.RUnlock()
		stale := 0
		if updated.IsZero() || time.Since(updated) > 6*time.Second || loadError != "" {
			stale = 1
		}
		fmt.Fprintf(w, "# HELP mcp_gateway_task_load_stale Cached task load is unavailable, failed, or older than six seconds.\n# TYPE mcp_gateway_task_load_stale gauge\nmcp_gateway_task_load_stale %d\n", stale)
		if !updated.IsZero() {
			fmt.Fprintf(w, "# HELP mcp_gateway_task_load_age_seconds Age of last successful admission load refresh.\n# TYPE mcp_gateway_task_load_age_seconds gauge\nmcp_gateway_task_load_age_seconds %g\n", max(0, time.Since(updated).Seconds()))
		}
	}
}
