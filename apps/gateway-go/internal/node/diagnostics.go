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
// until the first snapshot arrives.
func (n *Node) serveReadiness(w http.ResponseWriter, _ *http.Request) {
	n.mu.RLock()
	hasDoc := n.document != nil
	n.mu.RUnlock()
	if hasDoc {
		writeJSON(w, 200, map[string]string{"status": "ready"})
		return
	}
	writeJSON(w, 503, map[string]string{"status": "not-ready", "reason": "no route snapshot"})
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
	writeJSON(w, 200, map[string]any{"revision": n.controlClient.CurrentRevision()})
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
}
