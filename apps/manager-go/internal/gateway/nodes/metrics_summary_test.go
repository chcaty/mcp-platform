package nodes

import (
	"math"
	"reflect"
	"testing"
	"time"
)

func metricSeries(server, tool string, success, failure uint64, seconds float64) ToolMetricSeries {
	return ToolMetricSeries{ServerID: server, Tool: tool, Count: success + failure, Success: success, Error: failure, DurationSum: seconds}
}

func TestSummarizeToolMetricsAggregatesWindowAndWeightsDuration(t *testing.T) {
	now := time.Date(2026, time.October, 29, 12, 30, 30, 0, time.UTC)
	minute := now.Truncate(time.Minute).UnixMilli()
	nodes := []ToolMetrics{
		{ID: "first", Status: "ok", Enabled: true, Calls: []ToolCall{},
			Series: []ToolMetricSeries{metricSeries("server", "run", 8, 2, 10)},
			Recent: []ToolMetricMinute{
				{ToolMetricSeries: metricSeries("server", "run", 1, 0, 1), MinuteStart: minute - 60_000},
				{ToolMetricSeries: metricSeries("server", "run", 99, 0, 99), MinuteStart: minute - 15*60_000},
			}},
		{ID: "second", Status: "ok", Enabled: true, Calls: []ToolCall{},
			Series: []ToolMetricSeries{metricSeries("server", "run", 19, 1, 60)},
			Recent: []ToolMetricMinute{
				{ToolMetricSeries: metricSeries("server", "run", 2, 1, 9), MinuteStart: minute - 60_000},
				{ToolMetricSeries: metricSeries("server", "run", 99, 0, 99), MinuteStart: minute + 60_000},
				{ToolMetricSeries: metricSeries("server", "run", 99, 0, 99), MinuteStart: minute + 1},
			}},
	}
	view := SummarizeToolMetrics(nodes, ToolMetricsQuery{WindowMinutes: 15}, now)
	if view.GeneratedAt != now.UnixMilli() || view.From != minute-14*60_000 || view.To != now.UnixMilli() {
		t.Fatalf("unexpected window: %+v", view)
	}
	if view.Summary.Count != 4 || view.Summary.Error != 1 || view.Summary.Success != 3 || view.Summary.ErrorRate != .25 || view.Summary.AverageDurationMs != 2500 {
		t.Fatalf("window summary = %+v", view.Summary)
	}
	if view.Summary.CallsPerMinute == nil || math.Abs(*view.Summary.CallsPerMinute-4.0/15) > 1e-12 {
		t.Fatalf("throughput = %v", view.Summary.CallsPerMinute)
	}
	if len(view.Series) != 1 || view.Series[0].Count != 4 || len(view.Recent) != 1 || view.Recent[0].Count != 4 {
		t.Fatalf("node series were not merged: %+v / %+v", view.Series, view.Recent)
	}
	if view.Cumulative.Count != 30 || view.Cumulative.DurationSum != 70 || view.Cumulative.CallsPerMinute != nil {
		t.Fatalf("cumulative counters must retain their own scope without inventing uptime: %+v", view.Cumulative)
	}
	if view.Coverage.Total != 2 || view.Coverage.Available != 2 || !view.Coverage.CallsAvailable || view.Coverage.Legacy != 0 {
		t.Fatalf("coverage = %+v", view.Coverage)
	}
	if nodes[0].Recent[0].Count != 1 || nodes[1].Recent[0].Count != 3 {
		t.Fatal("aggregation mutated node counters")
	}
}

func TestSummarizeToolMetricsScopesCoverageAndKeepsRecoveryOptions(t *testing.T) {
	now := time.Now()
	nodes := []ToolMetrics{
		{ID: "modern", Status: "ok", Enabled: true, Recent: []ToolMetricMinute{}, Calls: []ToolCall{}, Series: []ToolMetricSeries{metricSeries("s", "old-tool", 1, 0, .1)}},
		{ID: "legacy", Status: "ok", Enabled: true, Series: []ToolMetricSeries{metricSeries("other", "other-tool", 2, 0, .2)}},
		{ID: "disabled", Status: "ok", Series: []ToolMetricSeries{metricSeries("ignored", "ignored", 99, 0, 1)}},
		{ID: "failed", Status: "error", Error: "unavailable"},
	}
	view := SummarizeToolMetrics(nodes, ToolMetricsQuery{WindowMinutes: 30, ServerID: "s"}, now)
	if view.Coverage.Total != 4 || view.Coverage.Available != 2 || view.Coverage.Disabled != 1 || view.Coverage.Failed != 1 || view.Coverage.Legacy != 1 || view.Coverage.CallsAvailable {
		t.Fatalf("partial coverage = %+v", view.Coverage)
	}
	if view.Summary.Count != 0 || view.Cumulative.Count != 1 || !reflect.DeepEqual(view.Options.Tools, []string{"old-tool"}) || !reflect.DeepEqual(view.Options.Servers, []string{"other", "s"}) {
		t.Fatalf("empty window must not erase cumulative options: %+v", view)
	}
	scoped := SummarizeToolMetrics(nodes, ToolMetricsQuery{NodeID: "modern"}, now)
	if scoped.Coverage.Total != 1 || !scoped.Coverage.CallsAvailable || len(scoped.Nodes) != 4 || len(scoped.Options.Nodes) != 4 {
		t.Fatalf("node filter lost diagnostics or changed its coverage: %+v", scoped)
	}
	missing := SummarizeToolMetrics(nodes, ToolMetricsQuery{NodeID: "removed"}, now)
	if missing.Coverage.Total != 0 || missing.Summary.Count != 0 || len(missing.Calls) != 0 || missing.Coverage.CallsAvailable {
		t.Fatalf("unknown selection fabricated metrics: %+v", missing)
	}
}

func TestSummarizeToolMetricsFiltersSamplesWithoutChangingCounters(t *testing.T) {
	now := time.Now()
	minute := now.Truncate(time.Minute).UnixMilli()
	node := ToolMetrics{ID: "node", Status: "ok", Enabled: true, Recent: []ToolMetricMinute{{MinuteStart: minute, ToolMetricSeries: metricSeries("s", "t", 3, 1, 2)}}, Calls: []ToolCall{
		{Timestamp: now.UnixMilli(), ServerID: "s", Tool: "t", Status: "error", DurationMs: 900},
		{Timestamp: now.UnixMilli() - 1, ServerID: "s", Tool: "t", Status: "success", DurationMs: 900},
		{Timestamp: now.UnixMilli() - 2, ServerID: "s", Tool: "t", Status: "error", DurationMs: 100},
		{Timestamp: now.UnixMilli() - 3, ServerID: "another", Tool: "t", Status: "error", DurationMs: 900},
		{Timestamp: now.UnixMilli() + 1, ServerID: "s", Tool: "t", Status: "error", DurationMs: 900},
		{Timestamp: minute - 60*60_000, ServerID: "s", Tool: "t", Status: "error", DurationMs: 900},
	}}
	view := SummarizeToolMetrics([]ToolMetrics{node}, ToolMetricsQuery{ServerID: "s", Tool: "t", Status: "error", MinDurationMs: 750}, now)
	if view.Summary.Count != 4 || len(view.Calls) != 1 || view.Calls[0].DurationMs != 900 || view.Calls[0].NodeID != "node" || view.SampledCallsCount != 1 {
		t.Fatalf("call filters changed counters or leaked unrelated samples: %+v", view)
	}
}

func TestSummarizeToolMetricsCapsAndOrdersSamples(t *testing.T) {
	now := time.Now()
	nodes := []ToolMetrics{{ID: "first", Status: "ok", Enabled: true}, {ID: "second", Status: "ok", Enabled: true}}
	for index := range nodes {
		for offset := range 150 {
			nodes[index].Calls = append(nodes[index].Calls, ToolCall{Timestamp: now.UnixMilli() - int64(offset*2+index), ServerID: "s", Tool: "t", Status: "success"})
		}
	}
	view := SummarizeToolMetrics(nodes, ToolMetricsQuery{}, now)
	if len(view.Calls) != 200 || !view.Coverage.CallsTruncated || view.SampledCallsCount != 300 {
		t.Fatalf("sample bound = %d, sampled = %d, truncated = %t", len(view.Calls), view.SampledCallsCount, view.Coverage.CallsTruncated)
	}
	for index, call := range view.Calls {
		if call.Timestamp != now.UnixMilli()-int64(index) {
			t.Fatalf("call %d is not newest first: %+v", index, call)
		}
	}
	scoped := SummarizeToolMetrics(nodes, ToolMetricsQuery{NodeID: "first"}, now)
	if len(scoped.Calls) != 150 || scoped.Coverage.CallsTruncated || scoped.Coverage.Total != 1 {
		t.Fatalf("node filtering did not precede truncation: %+v", scoped.Coverage)
	}
}
