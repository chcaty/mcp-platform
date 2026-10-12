// Package metrics renders Prometheus exposition format.
//
// The metric names and labels are a contract with the deployments that consume
// them: the Helm chart's external autoscaler reads `mcp_active_tasks`, and the
// existing dashboards and alerts read the `mcp_server_*` series. This file is
// therefore a line-by-line port of the removed apps/gateway/src/metrics.ts rather than an
// idiomatic re-design.
//
// The one metric that matters to an autoscaler is `mcp_active_tasks`: the number
// of tasks a server is currently working on. A CPU-based HPA reacts only after
// the work has already saturated a replica, whereas task count *is* the backlog.
//
// The admission-control series (`mcp_gateway_admission_mode`, `mcp_admission_*`)
// are emitted only while admission control is enabled, exactly like the Node
// Gateway: the mode gauge is what tells a dashboard whether the ceiling is being
// observed or enforced.
package metrics

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// ServerMetrics holds per-server metrics data.
type ServerMetrics struct {
	ServerID     string
	ReadyPods    int
	DrainingPods int
	Connected    bool
}

// TaskCount holds active task count for a server.
type TaskCount struct {
	ServerID string
	Value    int
}

// Input is the data needed to render metrics.
type Input struct {
	Servers []ServerMetrics
	// ActiveTasks is the active (non-terminal) task count per server, read from
	// the shared store.
	ActiveTasks []TaskCount
	// TaskStoreEnabled reports whether task state is shared through a database.
	TaskStoreEnabled bool
	// TaskCountsAvailable reports whether ActiveTasks is a complete reading. When
	// false the store could not be read, and `mcp_active_tasks` is omitted
	// entirely rather than reported as 0: an absent metric makes the autoscaler
	// hold its current size, while a fabricated 0 would scale a busy server down.
	TaskCountsAvailable bool
	// Revision is the applied route snapshot revision; empty omits the series.
	Revision string
	// Admission carries the admission-control state. Nil omits every admission
	// series, which is what GATEWAY_ADMISSION_MODE=off wants: emitting a mode
	// gauge would claim protection that is not in force.
	Admission *AdmissionMetrics
	// TaskListen is local subscription pressure and downstream read volume.
	TaskListen *TaskListenMetrics
}

type TaskListenMetrics struct {
	Active     int64
	Reads      uint64
	ReadErrors uint64
	Rejected   uint64
}

// AdmissionMetrics is the admission-control state a dashboard reads.
type AdmissionMetrics struct {
	// Mode is off/observe/enforce; it is a label rather than a separate gauge so
	// a dashboard can show "observing" versus "enforcing" without joining series.
	Mode string
	// Rejected and WouldReject are counters keyed by server id.
	Rejected    map[string]int
	WouldReject map[string]int
	// Waiting and Held are gauges keyed by server id.
	Waiting map[string]int
	Held    map[string]int
}

// sample is one labelled series value.
type sample struct {
	labels map[string]string
	value  float64
}

// Render produces Prometheus exposition format text.
func Render(input *Input) string {
	var lines []string

	lines = append(lines,
		"# HELP mcp_gateway_up Whether this Gateway process is serving requests.",
		"# TYPE mcp_gateway_up gauge",
		"mcp_gateway_up 1",
		"# HELP mcp_gateway_task_store_enabled Whether task state is shared through a database (1) or local to this process (0).",
		"# TYPE mcp_gateway_task_store_enabled gauge",
		"mcp_gateway_task_store_enabled "+boolValue(input.TaskStoreEnabled),
	)
	if listen := input.TaskListen; listen != nil {
		lines = append(lines,
			"# HELP mcp_task_listen_active Active task subscription streams on this Gateway.",
			"# TYPE mcp_task_listen_active gauge",
			fmt.Sprintf("mcp_task_listen_active %d", listen.Active),
			"# HELP mcp_task_listen_reads_total Task status reads made for subscriptions.",
			"# TYPE mcp_task_listen_reads_total counter",
			fmt.Sprintf("mcp_task_listen_reads_total %d", listen.Reads),
			"# HELP mcp_task_listen_read_errors_total Failed task status reads made for subscriptions.",
			"# TYPE mcp_task_listen_read_errors_total counter",
			fmt.Sprintf("mcp_task_listen_read_errors_total %d", listen.ReadErrors),
			"# HELP mcp_task_listen_rejected_total Task subscriptions rejected at the stream limit.",
			"# TYPE mcp_task_listen_rejected_total counter",
			fmt.Sprintf("mcp_task_listen_rejected_total %d", listen.Rejected),
		)
	}

	if input.Revision != "" {
		// The revision itself is a label and both series carry the value 1: a
		// numeric metric whose value *is* the revision makes every revision
		// change look like a rate spike to Prometheus.
		lines = append(lines,
			"# HELP mcp_gateway_route_revision Revision of the route snapshot currently applied.",
			"# TYPE mcp_gateway_route_revision gauge",
			"mcp_gateway_route_revision 1",
			"# HELP mcp_gateway_route_revision_info Route snapshot revision as a label.",
			"# TYPE mcp_gateway_route_revision_info gauge",
			fmt.Sprintf("mcp_gateway_route_revision_info{revision=\"%s\"} 1", escapeLabelValue(input.Revision)),
		)
	}

	// Union the store's reading with the servers this snapshot knows about, so a
	// server with no active task still gets an explicit 0. Omitting the zero
	// series looks harmless but breaks the autoscaler: the HPA cannot distinguish
	// "no tasks" from "no metric", so a series that disappears together with the
	// last task leaves it fetching nothing and stuck at its current size. A
	// leftover record for an already-removed server is kept rather than dropped.
	activeTasks := make(map[string]int, len(input.ActiveTasks))
	if input.TaskCountsAvailable {
		for _, count := range input.ActiveTasks {
			activeTasks[count.ServerID] = count.Value
		}
		for _, server := range input.Servers {
			if _, ok := activeTasks[server.ServerID]; !ok {
				activeTasks[server.ServerID] = 0
			}
		}
	}
	activeSamples := make([]sample, 0, len(activeTasks))
	for serverID, value := range activeTasks {
		activeSamples = append(activeSamples, sample{
			labels: map[string]string{"server_id": serverID},
			value:  float64(value),
		})
	}
	sortSamples(activeSamples)
	lines = append(lines, renderSeries("mcp_active_tasks", kindGauge,
		"Tasks a server is currently working on, from the shared task store.",
		activeSamples)...)

	readySamples := make([]sample, 0, len(input.Servers))
	drainingSamples := make([]sample, 0, len(input.Servers))
	connectedSamples := make([]sample, 0, len(input.Servers))
	for _, server := range input.Servers {
		labels := map[string]string{"server_id": server.ServerID}
		readySamples = append(readySamples, sample{labels: labels, value: float64(server.ReadyPods)})
		drainingSamples = append(drainingSamples, sample{labels: labels, value: float64(server.DrainingPods)})
		connectedSamples = append(connectedSamples, sample{labels: labels, value: boolNumber(server.Connected)})
	}
	lines = append(lines, renderSeries("mcp_server_ready_replicas", kindGauge,
		"MCP replicas published as ready and eligible for new work.", readySamples)...)
	lines = append(lines, renderSeries("mcp_server_draining_replicas", kindGauge,
		"MCP replicas still serving tasks but excluded from new work.", drainingSamples)...)
	lines = append(lines, renderSeries("mcp_server_downstream_connected", kindGauge,
		"Whether this Gateway holds a usable connection to the server (1) or not (0).", connectedSamples)...)

	if admission := input.Admission; admission != nil {
		// The mode is a label rather than a separate gauge so a dashboard can
		// show "observing" versus "enforcing" without joining two series.
		lines = append(lines, renderSeries("mcp_gateway_admission_mode", kindGauge,
			"Admission-control mode of this Gateway (1 for the active mode).",
			[]sample{{labels: map[string]string{"mode": admission.Mode}, value: 1}})...)
		lines = append(lines, renderSeries("mcp_admission_rejected_total", kindCounter,
			"Calls rejected because a replica was at its admission ceiling.",
			serverSamples(admission.Rejected))...)
		lines = append(lines, renderSeries("mcp_admission_would_reject_total", kindCounter,
			"Calls that observe mode counted as over a replica's ceiling but still served.",
			serverSamples(admission.WouldReject))...)
		lines = append(lines, renderSeries("mcp_admission_waiting", kindGauge,
			"Synchronous calls currently waiting for a replica slot.",
			serverSamples(admission.Waiting))...)
		lines = append(lines, renderSeries("mcp_admission_held", kindGauge,
			"Calls admitted and counted against the ceiling that have no durable record yet.",
			serverSamples(admission.Held))...)
	}

	return strings.Join(lines, "\n") + "\n"
}

// serverSamples renders a per-server map as sorted labelled samples, so the
// exposition is byte-stable across scrapes.
func serverSamples(values map[string]int) []sample {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	samples := make([]sample, 0, len(keys))
	for _, key := range keys {
		samples = append(samples, sample{labels: map[string]string{"server_id": key}, value: float64(values[key])})
	}
	return samples
}

// Metric kinds, as they appear in the `# TYPE` line.
const (
	kindGauge   = "gauge"
	kindCounter = "counter"
)

// renderSeries renders one labelled metric family, or nothing when there are no
// series. A family with no series is omitted rather than emitted with only its
// HELP/TYPE lines: the `mcp_active_tasks` family is the autoscaler's input, and
// an empty family would tell a dashboard the series disappeared.
//
// A gauge and a counter differ only in the `# TYPE` line, so they share this
// function. The TypeScript original had two near-identical copies because it had
// no way to abstract over the difference; Go does not need that shape.
func renderSeries(name, kind, help string, samples []sample) []string {
	if len(samples) == 0 {
		return nil
	}
	lines := []string{
		fmt.Sprintf("# HELP %s %s", name, help),
		fmt.Sprintf("# TYPE %s %s", name, kind),
	}
	for _, s := range samples {
		lines = append(lines, fmt.Sprintf("%s%s %s", name, renderLabels(s.labels), formatValue(s.value)))
	}
	return lines
}

// renderLabels renders `{k="v",...}` in sorted key order, or "" when unlabelled.
func renderLabels(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s=\"%s\"", key, escapeLabelValue(labels[key])))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// sortSamples orders series by their server_id label so the exposition is stable
// between scrapes.
func sortSamples(samples []sample) {
	sort.Slice(samples, func(i, j int) bool {
		return samples[i].labels["server_id"] < samples[j].labels["server_id"]
	})
}

// formatValue renders a value the way Prometheus expects a small count.
func formatValue(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

// boolValue renders 1 or 0.
func boolValue(value bool) string {
	return formatValue(boolNumber(value))
}

// boolNumber renders a boolean gauge as 1 or 0.
func boolNumber(value bool) float64 {
	if value {
		return 1
	}
	return 0
}

// escapeLabelValue escapes a Prometheus label value: backslash, double quote and
// newline.
func escapeLabelValue(value string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(value)
}
