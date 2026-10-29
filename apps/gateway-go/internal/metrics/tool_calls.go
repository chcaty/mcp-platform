package metrics

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

var toolDurationBuckets = [...]float64{0.1, 0.5, 1, 5, 30, 60}

const maxToolSeries = 1024
const recentMinutes = 60

// ToolMetricSeries is one process-local tool call counter.
type ToolMetricSeries struct {
	ServerID    string  `json:"serverId"`
	Tool        string  `json:"tool"`
	Success     uint64  `json:"success"`
	Error       uint64  `json:"error"`
	DurationSum float64 `json:"durationSum"`
	Count       uint64  `json:"count"`
}

type ToolMetricMinute struct {
	ToolMetricSeries
	MinuteStart int64 `json:"minuteStart"`
}

type toolMetricCounters struct {
	ToolMetricSeries
	Buckets [len(toolDurationBuckets)]uint64
}

// ToolCallMetrics keeps bounded, process-local counters for calls through one
// Gateway replica. Its methods may be called by concurrent HTTP requests.
type ToolCallMetrics struct {
	mu       sync.Mutex
	now      func() time.Time
	series   map[string]*toolMetricCounters
	recent   map[int64]map[string]*ToolMetricMinute
	calls    []ToolCallRecord
	nextCall int
}

func NewToolCallMetrics() *ToolCallMetrics {
	return &ToolCallMetrics{now: time.Now, series: make(map[string]*toolMetricCounters), recent: make(map[int64]map[string]*ToolMetricMinute)}
}

func toolMetricKey(serverID, tool string) string { return serverID + "\x00" + tool }

func (m *ToolCallMetrics) Observe(serverID, tool, status string, duration time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	seconds := math.Max(0, duration.Seconds())
	m.recordToolCall(serverID, tool, status, seconds*1000, now.UnixMilli())
	key := toolMetricKey(serverID, tool)
	if _, exists := m.series[key]; !exists && len(m.series) >= maxToolSeries {
		serverID, tool = "__other__", "__other__"
		key = toolMetricKey(serverID, tool)
	}
	item := m.series[key]
	if item == nil {
		item = &toolMetricCounters{ToolMetricSeries: ToolMetricSeries{ServerID: serverID, Tool: tool}}
		m.series[key] = item
	}
	if status == "error" {
		item.Error++
	} else {
		item.Success++
	}
	item.Count++
	item.DurationSum += seconds
	for index, bound := range toolDurationBuckets {
		if seconds <= bound {
			item.Buckets[index]++
		}
	}
	minuteStart := now.UnixMilli() / 60_000 * 60_000
	m.prune(minuteStart)
	minute := m.recent[minuteStart]
	if minute == nil {
		minute = make(map[string]*ToolMetricMinute)
		m.recent[minuteStart] = minute
	}
	recent := minute[key]
	if recent == nil {
		recent = &ToolMetricMinute{ToolMetricSeries: ToolMetricSeries{ServerID: serverID, Tool: tool}, MinuteStart: minuteStart}
		minute[key] = recent
	}
	if status == "error" {
		recent.Error++
	} else {
		recent.Success++
	}
	recent.Count++
	recent.DurationSum += seconds
}

func (m *ToolCallMetrics) prune(current int64) {
	oldest := current - (recentMinutes-1)*60_000
	for minute := range m.recent {
		if minute < oldest || minute > current {
			delete(m.recent, minute)
		}
	}
}

func (m *ToolCallMetrics) Snapshot() ([]ToolMetricSeries, []ToolMetricMinute) {
	if m == nil {
		return []ToolMetricSeries{}, []ToolMetricMinute{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prune(m.now().UnixMilli() / 60_000 * 60_000)
	series := make([]ToolMetricSeries, 0, len(m.series))
	for _, item := range m.series {
		series = append(series, item.ToolMetricSeries)
	}
	sort.Slice(series, func(i, j int) bool {
		if series[i].ServerID != series[j].ServerID {
			return series[i].ServerID < series[j].ServerID
		}
		return series[i].Tool < series[j].Tool
	})
	recent := make([]ToolMetricMinute, 0)
	for _, minute := range m.recent {
		for _, item := range minute {
			recent = append(recent, *item)
		}
	}
	sort.Slice(recent, func(i, j int) bool {
		if recent[i].MinuteStart != recent[j].MinuteStart {
			return recent[i].MinuteStart < recent[j].MinuteStart
		}
		if recent[i].ServerID != recent[j].ServerID {
			return recent[i].ServerID < recent[j].ServerID
		}
		return recent[i].Tool < recent[j].Tool
	})
	return series, recent
}

func (m *ToolCallMetrics) Render() string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	lines := []string{
		"# HELP mcp_tool_calls_total Tool calls handled by this Gateway replica.",
		"# TYPE mcp_tool_calls_total counter",
		"# HELP mcp_tool_call_duration_seconds Tool call duration on this Gateway replica.",
		"# TYPE mcp_tool_call_duration_seconds histogram",
	}
	keys := make([]string, 0, len(m.series))
	for key := range m.series {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		item := m.series[key]
		labels := fmt.Sprintf("server_id=\"%s\",tool=\"%s\"", escapeLabelValue(item.ServerID), escapeLabelValue(item.Tool))
		lines = append(lines, fmt.Sprintf("mcp_tool_calls_total{%s,status=\"success\"} %d", labels, item.Success))
		lines = append(lines, fmt.Sprintf("mcp_tool_calls_total{%s,status=\"error\"} %d", labels, item.Error))
		for index, bound := range toolDurationBuckets {
			lines = append(lines, fmt.Sprintf("mcp_tool_call_duration_seconds_bucket{%s,le=\"%g\"} %d", labels, bound, item.Buckets[index]))
		}
		lines = append(lines, fmt.Sprintf("mcp_tool_call_duration_seconds_bucket{%s,le=\"+Inf\"} %d", labels, item.Count))
		lines = append(lines, fmt.Sprintf("mcp_tool_call_duration_seconds_sum{%s} %g", labels, item.DurationSum))
		lines = append(lines, fmt.Sprintf("mcp_tool_call_duration_seconds_count{%s} %d", labels, item.Count))
	}
	return strings.Join(lines, "\n") + "\n"
}
