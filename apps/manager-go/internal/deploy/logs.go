package deploy

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/mcp-platform/manager/internal/foundation/logreader"
	"github.com/mcp-platform/manager/internal/runtime"
)

// LogSlice is one page of a deployment operation log.
type LogSlice = logreader.Slice

// ReadLog returns the last `lines` lines of a deployment's operation log. A
// missing log is an empty result, not an error.
func (m *Manager) ReadLog(ctx context.Context, id string, lines int) ([]string, error) {
	if lines == 0 {
		lines = defaultReadLogLines
	}
	slice, err := logreader.Default.ReadSlice(ctx, filepath.Join(m.logDirectory, id+".log"), lines, true, 0)
	if err != nil {
		return nil, err
	}
	return slice.Lines, nil
}

// ReadLogSlice reads `lines` lines after `offset` of a deployment's operation
// log, together with the current total line count. A missing log is an empty
// result, not an error.
func (m *Manager) ReadLogSlice(ctx context.Context, id string, lines, offset int) (LogSlice, error) {
	if lines == 0 {
		lines = defaultReadLogLines
	}
	return logreader.Default.ReadSlice(ctx, filepath.Join(m.logDirectory, id+".log"), lines, false, offset)
}

// ReadLogCursor reads a bounded byte page, including rotation and continuation metadata.
func (m *Manager) ReadLogCursor(ctx context.Context, id string, count int, cursor logreader.Cursor) (logreader.Page, error) {
	return logreader.Default.ReadCursor(ctx, filepath.Join(m.logDirectory, id+".log"), count, cursor)
}

// ContainerLogs is the runtime's own container log output.
type ContainerLogs struct {
	Lines   []string `json:"lines"`
	Missing bool     `json:"missing,omitempty"`
}

// ReadContainerLogs reads the most recent stdout/stderr of the backing
// container (not the platform-side operation log). Missing is true when the
// instance no longer exists.
func (m *Manager) ReadContainerLogs(ctx context.Context, id string, lines int, since string) (ContainerLogs, error) {
	if lines == 0 {
		lines = defaultContainerLogLines
	}
	result, err := m.driver.Logs(ctx, id, runtime.LogsOptions{Lines: lines, Since: since})
	if err != nil {
		return ContainerLogs{}, err
	}
	logs := ContainerLogs{Lines: result.Lines, Missing: result.Missing}
	if logs.Lines == nil {
		logs.Lines = []string{}
	}
	return logs, nil
}

// appendOperationLog appends one line to the per-deployment operation log,
// created on demand. A logging failure is never fatal, mirroring the TS
// implementation's swallowed append error.
func (m *Manager) appendOperationLog(id, line string) {
	if err := os.MkdirAll(m.logDirectory, 0o755); err != nil {
		slog.Warn("deployment log directory unavailable", "deployment", id, "error", err)
		return
	}
	file, err := os.OpenFile(filepath.Join(m.logDirectory, id+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		slog.Warn("deployment log open failed", "deployment", id, "error", err)
		return
	}
	defer func() { _ = file.Close() }()
	if _, err := file.WriteString(line + "\n"); err != nil {
		slog.Warn("deployment log write failed", "deployment", id, "error", err)
	}
}
