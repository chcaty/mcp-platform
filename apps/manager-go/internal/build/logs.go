package build

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/mcp-platform/manager/internal/foundation/logreader"
)

// LogSlice is one page of a job log.
type LogSlice = logreader.Slice

// ReadLog returns the last lines lines of a job log.
func (m *Manager) ReadLog(ctx context.Context, id string, lines int) ([]string, error) {
	if lines < 0 {
		lines = 0
	}
	slice, err := m.ReadLogSlice(ctx, id, lines, "tail", 0)
	if err != nil {
		return nil, err
	}
	return slice.Lines, nil
}

// ReadLogSlice reads a page of a job log. When mode is "offset", count is the
// maximum number of lines after offset; "tail" returns the last count lines
// (offset is ignored). Empty lines are filtered out. A missing log file is an
// empty page, not an error.
func (m *Manager) ReadLogSlice(ctx context.Context, id string, count int, mode string, offset int) (LogSlice, error) {
	return logreader.Default.ReadSlice(ctx, filepath.Join(m.logDirectory, id+".log"), count, mode == "tail", offset)
}

// ReadLogCursor reads a bounded byte page, including rotation and continuation metadata.
func (m *Manager) ReadLogCursor(ctx context.Context, id string, count int, cursor logreader.Cursor) (logreader.Page, error) {
	return logreader.Default.ReadCursor(ctx, filepath.Join(m.logDirectory, id+".log"), count, cursor)
}

// appendLog appends text to the job's log file. A build that runs but cannot
// write its log must not look like a build that produced no output, so the
// failure is reported once per job instead of being swallowed.
func (m *Manager) appendLog(jobID, text string) {
	if text == "" {
		return
	}
	if err := os.MkdirAll(m.logDirectory, 0o755); err != nil {
		m.warnLogOnce(jobID, err)
		return
	}
	file, err := os.OpenFile(filepath.Join(m.logDirectory, jobID+".log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		m.warnLogOnce(jobID, err)
		return
	}
	defer func() { _ = file.Close() }()
	if _, err := file.WriteString(text); err != nil {
		m.warnLogOnce(jobID, err)
	}
}

func (m *Manager) warnLogOnce(jobID string, err error) {
	m.mu.Lock()
	if m.logWarnings == nil {
		m.logWarnings = map[string]bool{}
	}
	if m.logWarnings[jobID] {
		m.mu.Unlock()
		return
	}
	m.logWarnings[jobID] = true
	m.mu.Unlock()
	slog.Warn("build: cannot write job log", "jobId", jobID, "directory", m.logDirectory, "error", err)
}
