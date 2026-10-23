package metrics

import (
	"strings"
	"testing"
	"time"
)

func TestToolCallMetricsSnapshotAndRetention(t *testing.T) {
	minute := time.UnixMilli(1_800_000_000_000)
	m := NewToolCallMetrics()
	m.now = func() time.Time { return minute }
	m.Observe("server", "search", "success", 200*time.Millisecond)
	m.Observe("server", "search", "error", 2*time.Second)
	series, recent := m.Snapshot()
	if len(series) != 1 || series[0].Success != 1 || series[0].Error != 1 || series[0].Count != 2 || len(recent) != 1 {
		t.Fatalf("unexpected metrics: series=%+v recent=%+v", series, recent)
	}
	if recent[0].MinuteStart != minute.UnixMilli() || recent[0].Count != 2 {
		t.Fatalf("wrong minute bucket: %+v", recent[0])
	}
	output := m.Render()
	if !strings.Contains(output, `mcp_tool_calls_total{server_id="server",tool="search",status="error"} 1`) ||
		!strings.Contains(output, `mcp_tool_call_duration_seconds_bucket{server_id="server",tool="search",le="0.5"} 1`) {
		t.Fatalf("Prometheus series missing: %s", output)
	}
	m.now = func() time.Time { return minute.Add(60 * time.Minute) }
	_, recent = m.Snapshot()
	if len(recent) != 0 {
		t.Fatalf("old minute was not pruned: %+v", recent)
	}
}
