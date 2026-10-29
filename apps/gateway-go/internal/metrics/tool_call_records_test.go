package metrics

import (
	"fmt"
	"testing"
	"time"
)

func TestRecentToolCallsRetainCompletedRequestMetadata(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	m := NewToolCallMetrics()
	m.now = func() time.Time { return now }
	m.Observe("server", "first", "success", 1500*time.Microsecond)
	now = now.Add(time.Millisecond)
	m.Observe("server", "second", "error", -time.Second)
	calls := m.RecentCalls()
	if len(calls) != 2 || calls[0].Tool != "second" || calls[0].Status != "error" || calls[0].Timestamp != now.UnixMilli() || calls[0].DurationMs != 0 {
		t.Fatalf("newest call = %+v", calls)
	}
	if calls[1].ServerID != "server" || calls[1].Tool != "first" || calls[1].Status != "success" || calls[1].DurationMs != 1.5 {
		t.Fatalf("oldest call = %+v", calls[1])
	}
	calls[0].Tool = "mutated"
	if m.RecentCalls()[0].Tool != "second" {
		t.Fatal("caller mutated retained records")
	}
}

func TestRecentToolCallsAreBounded(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	m := NewToolCallMetrics()
	m.now = func() time.Time { return now }
	for index := 0; index < maxRecentToolCalls+5; index++ {
		now = now.Add(time.Millisecond)
		m.Observe("server", fmt.Sprint(index), "success", time.Millisecond)
	}
	calls := m.RecentCalls()
	if len(calls) != maxRecentToolCalls {
		t.Fatalf("record count = %d, want %d", len(calls), maxRecentToolCalls)
	}
	if calls[0].Tool != "504" || calls[len(calls)-1].Tool != "5" {
		t.Fatalf("bounded records = newest %+v, oldest %+v", calls[0], calls[len(calls)-1])
	}
}

func TestRecentToolCallsExpireWithMinuteWindow(t *testing.T) {
	now := time.UnixMilli(1_800_000_030_000)
	current := now
	oldest := current.Truncate(time.Minute).Add(-(recentMinutes - 1) * time.Minute)
	m := NewToolCallMetrics()
	m.now = func() time.Time { return now }
	now = oldest.Add(-time.Millisecond)
	m.Observe("server", "expired", "success", time.Millisecond)
	now = oldest
	m.Observe("server", "boundary", "success", time.Millisecond)
	now = current.Add(time.Millisecond)
	m.Observe("server", "future", "success", time.Millisecond)
	now = current
	calls := m.RecentCalls()
	if len(calls) != 1 || calls[0].Tool != "boundary" {
		t.Fatalf("window records = %+v", calls)
	}
	for _, call := range m.calls {
		if call.Tool == "expired" || call.Tool == "future" {
			t.Fatalf("expired metadata retained: %+v", call)
		}
	}
	now = current.Add(time.Hour)
	if calls = m.RecentCalls(); len(calls) != 0 {
		t.Fatalf("records did not expire: %+v", calls)
	}
}

func TestRecentToolCallsKeepLabelsAfterSeriesSaturation(t *testing.T) {
	m := NewToolCallMetrics()
	for index := 0; index <= maxToolSeries; index++ {
		m.Observe("server", fmt.Sprint(index), "success", time.Millisecond)
	}
	if call := m.RecentCalls()[0]; call.ServerID != "server" || call.Tool != fmt.Sprint(maxToolSeries) {
		t.Fatalf("recent labels were replaced by overflow series: %+v", call)
	}
	var absent *ToolCallMetrics
	if records := absent.RecentCalls(); records == nil || len(records) != 0 {
		t.Fatalf("nil metrics = %+v", records)
	}
}
