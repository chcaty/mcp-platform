package metrics

const maxRecentToolCalls = 500

// ToolCallRecord describes a completed tools/call request. A successful task
// creation is the creation response, not the asynchronous task's final result.
// Arguments, result bodies, identity and credentials are deliberately absent.
type ToolCallRecord struct {
	Timestamp  int64   `json:"timestamp"`
	ServerID   string  `json:"serverId"`
	Tool       string  `json:"tool"`
	Status     string  `json:"status"`
	DurationMs float64 `json:"durationMs"`
}

// recordToolCall appends to a bounded ring while the caller holds m.mu. Unlike
// cumulative series, recent records retain the original labels at saturation.
func (m *ToolCallMetrics) recordToolCall(serverID, tool, status string, durationMs float64, timestamp int64) {
	if status != "error" {
		status = "success"
	}
	call := ToolCallRecord{Timestamp: timestamp, ServerID: serverID, Tool: tool, Status: status, DurationMs: durationMs}
	if len(m.calls) < maxRecentToolCalls {
		m.calls = append(m.calls, call)
		m.nextCall = len(m.calls) % maxRecentToolCalls
		return
	}
	m.calls[m.nextCall] = call
	m.nextCall = (m.nextCall + 1) % maxRecentToolCalls
}

// RecentCalls returns a defensive copy, newest first, in the same sixty-minute
// window as the minute counters. Reading lazily clears expired record metadata.
func (m *ToolCallMetrics) RecentCalls() []ToolCallRecord {
	if m == nil {
		return []ToolCallRecord{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now().UnixMilli()
	oldest := now/60_000*60_000 - (recentMinutes-1)*60_000
	calls := make([]ToolCallRecord, 0, len(m.calls))
	for offset := 0; offset < len(m.calls); offset++ {
		index := (m.nextCall - 1 - offset + len(m.calls)) % len(m.calls)
		call := m.calls[index]
		if call.Status == "" || call.Timestamp < oldest || call.Timestamp > now {
			m.calls[index] = ToolCallRecord{}
			continue
		}
		calls = append(calls, call)
	}
	return calls
}
