package nodes

import (
	"sort"
	"time"
)

const maxRecentCalls = 200

// ToolMetricsQuery selects metric scope separately from call-sample filters.
type ToolMetricsQuery struct {
	WindowMinutes int
	ServerID      string
	Tool          string
	NodeID        string
	Status        string
	MinDurationMs float64
}

type ToolMetricSummary struct {
	Count             uint64   `json:"count"`
	Success           uint64   `json:"success"`
	Error             uint64   `json:"error"`
	DurationSum       float64  `json:"durationSum"`
	ErrorRate         float64  `json:"errorRate"`
	AverageDurationMs float64  `json:"averageDurationMs"`
	CallsPerMinute    *float64 `json:"callsPerMinute,omitempty"`
}

type ToolMetricAggregate struct {
	ServerID string `json:"serverId"`
	Tool     string `json:"tool"`
	ToolMetricSummary
}

type ToolMetricCall struct {
	NodeID string `json:"nodeId"`
	ToolCall
}

type ToolMetricsCoverage struct {
	Total          int  `json:"total"`
	Available      int  `json:"available"`
	Disabled       int  `json:"disabled"`
	Failed         int  `json:"failed"`
	Legacy         int  `json:"legacy"`
	CallsAvailable bool `json:"callsAvailable"`
	CallsTruncated bool `json:"callsTruncated"`
}

type ToolMetricsOptions struct {
	Nodes   []string `json:"nodes"`
	Servers []string `json:"servers"`
	Tools   []string `json:"tools"`
}

// ToolMetricsView keeps the original node payload for existing clients while
// serving one consistent read model for the Console.
type ToolMetricsView struct {
	Nodes             []ToolMetrics         `json:"nodes"`
	GeneratedAt       int64                 `json:"generatedAt"`
	WindowMinutes     int                   `json:"windowMinutes"`
	From              int64                 `json:"from"`
	To                int64                 `json:"to"`
	Summary           ToolMetricSummary     `json:"summary"`
	Series            []ToolMetricAggregate `json:"series"`
	Recent            []ToolMetricMinute    `json:"recent"`
	Cumulative        ToolMetricSummary     `json:"cumulative"`
	Coverage          ToolMetricsCoverage   `json:"coverage"`
	Options           ToolMetricsOptions    `json:"options"`
	Calls             []ToolMetricCall      `json:"calls"`
	SampledCallsCount int                   `json:"sampledCallsCount"`
}

func (q ToolMetricsQuery) matches(serverID, tool string) bool {
	return (q.ServerID == "" || q.ServerID == serverID) && (q.Tool == "" || q.Tool == tool)
}

func (s *ToolMetricSummary) add(series ToolMetricSeries) {
	s.Count += series.Count
	s.Success += series.Success
	s.Error += series.Error
	s.DurationSum += series.DurationSum
}

func (s *ToolMetricSummary) finish(windowMinutes int) {
	if s.Count > 0 {
		s.ErrorRate = float64(s.Error) / float64(s.Count)
		s.AverageDurationMs = s.DurationSum / float64(s.Count) * 1_000
	}
	if windowMinutes > 0 {
		rate := float64(s.Count) / float64(windowMinutes)
		s.CallsPerMinute = &rate
	}
}

// SummarizeToolMetrics aggregates process-local counters exactly once per node.
// The requested window contains N minute buckets including the current partial
// minute; the rate is their count divided by N, not an instantaneous rate.
func SummarizeToolMetrics(nodes []ToolMetrics, query ToolMetricsQuery, now time.Time) ToolMetricsView {
	if query.WindowMinutes <= 0 {
		query.WindowMinutes = 60
	}
	current := now.Truncate(time.Minute).UnixMilli()
	view := ToolMetricsView{
		Nodes: nodes, GeneratedAt: now.UnixMilli(), WindowMinutes: query.WindowMinutes,
		From: current - int64(query.WindowMinutes-1)*time.Minute.Milliseconds(), To: now.UnixMilli(),
		Series: []ToolMetricAggregate{}, Recent: []ToolMetricMinute{}, Calls: []ToolMetricCall{},
	}
	rows := make(map[[2]string]*ToolMetricAggregate)
	minutes := make(map[minuteKey]*ToolMetricMinute)
	var callsSupported int
	for _, node := range nodes {
		if query.NodeID != "" && query.NodeID != node.ID {
			continue
		}
		view.Coverage.Total++
		if node.Status != "ok" {
			view.Coverage.Failed++
			continue
		}
		if !node.Enabled {
			view.Coverage.Disabled++
			continue
		}
		view.Coverage.Available++
		if node.Recent == nil {
			view.Coverage.Legacy++
		}
		if node.Calls != nil {
			callsSupported++
		}
		for _, series := range node.Series {
			if query.matches(series.ServerID, series.Tool) {
				view.Cumulative.add(series)
			}
		}
		for _, minute := range node.Recent {
			if minute.MinuteStart < view.From || minute.MinuteStart > current || minute.MinuteStart%time.Minute.Milliseconds() != 0 || !query.matches(minute.ServerID, minute.Tool) {
				continue
			}
			view.Summary.add(minute.ToolMetricSeries)
			key := [2]string{minute.ServerID, minute.Tool}
			row := rows[key]
			if row == nil {
				row = &ToolMetricAggregate{ServerID: minute.ServerID, Tool: minute.Tool}
				rows[key] = row
			}
			row.add(minute.ToolMetricSeries)
			bucketKey := minuteKey{minute.MinuteStart, minute.ServerID, minute.Tool}
			bucket := minutes[bucketKey]
			if bucket == nil {
				bucket = &ToolMetricMinute{ToolMetricSeries: ToolMetricSeries{ServerID: minute.ServerID, Tool: minute.Tool}, MinuteStart: minute.MinuteStart}
				minutes[bucketKey] = bucket
			}
			bucket.Count += minute.Count
			bucket.Success += minute.Success
			bucket.Error += minute.Error
			bucket.DurationSum += minute.DurationSum
		}
		for _, call := range node.Calls {
			if call.Timestamp < view.From || call.Timestamp > view.To || !query.matches(call.ServerID, call.Tool) || (call.Status != "success" && call.Status != "error") || (query.Status != "" && query.Status != "all" && query.Status != call.Status) || call.DurationMs < query.MinDurationMs {
				continue
			}
			view.Calls = append(view.Calls, ToolMetricCall{NodeID: node.ID, ToolCall: call})
		}
	}
	view.Summary.finish(query.WindowMinutes)
	view.Cumulative.finish(0) // Uptime is unknown, so no lifetime throughput is fabricated.
	for _, row := range rows {
		row.finish(query.WindowMinutes)
		view.Series = append(view.Series, *row)
	}
	sort.Slice(view.Series, func(i, j int) bool {
		left, right := view.Series[i], view.Series[j]
		if left.Count != right.Count {
			return left.Count > right.Count
		}
		if left.ServerID != right.ServerID {
			return left.ServerID < right.ServerID
		}
		return left.Tool < right.Tool
	})
	for _, minute := range minutes {
		view.Recent = append(view.Recent, *minute)
	}
	sort.Slice(view.Recent, func(i, j int) bool {
		left, right := view.Recent[i], view.Recent[j]
		if left.MinuteStart != right.MinuteStart {
			return left.MinuteStart < right.MinuteStart
		}
		if left.ServerID != right.ServerID {
			return left.ServerID < right.ServerID
		}
		return left.Tool < right.Tool
	})
	sort.SliceStable(view.Calls, func(i, j int) bool { return view.Calls[i].Timestamp > view.Calls[j].Timestamp })
	view.SampledCallsCount = len(view.Calls)
	view.Coverage.CallsTruncated = len(view.Calls) > maxRecentCalls
	if view.Coverage.CallsTruncated {
		view.Calls = view.Calls[:maxRecentCalls]
	}
	view.Coverage.CallsAvailable = callsSupported > 0 && callsSupported == view.Coverage.Available
	view.Options = toolMetricsOptions(nodes, query.ServerID)
	return view
}

type minuteKey struct {
	minuteStart int64
	serverID    string
	tool        string
}

func toolMetricsOptions(nodes []ToolMetrics, serverID string) ToolMetricsOptions {
	nodeIDs, serverIDs, tools := map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{}
	add := func(id, tool string) {
		serverIDs[id] = struct{}{}
		if serverID == "" || serverID == id {
			tools[tool] = struct{}{}
		}
	}
	for _, node := range nodes {
		nodeIDs[node.ID] = struct{}{}
		if node.Status != "ok" || !node.Enabled {
			continue
		}
		for _, series := range node.Series {
			add(series.ServerID, series.Tool)
		}
		for _, call := range node.Calls {
			add(call.ServerID, call.Tool)
		}
	}
	return ToolMetricsOptions{Nodes: sortedMetricKeys(nodeIDs), Servers: sortedMetricKeys(serverIDs), Tools: sortedMetricKeys(tools)}
}

func sortedMetricKeys(values map[string]struct{}) []string {
	keys := make([]string, 0, len(values))
	for value := range values {
		keys = append(keys, value)
	}
	sort.Strings(keys)
	return keys
}
