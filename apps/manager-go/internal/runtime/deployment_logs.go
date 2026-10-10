package runtime

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// LogSlice is one page of a deployment operation log.
type LogSlice struct {
	Lines []string `json:"lines"`
	Total int      `json:"total"`
}

// ReadLog returns the last `lines` lines of a deployment's operation log. A
// missing log is an empty result, not an error.
func (m *DeploymentManager) ReadLog(ctx context.Context, id string, lines int) ([]string, error) {
	if lines == 0 {
		lines = defaultReadLogLines
	}
	if lines < 1 {
		lines = 1
	}
	slice, err := m.ReadLogSlice(ctx, id, lines, 0)
	if err != nil {
		return nil, err
	}
	return slice.Lines, nil
}

// ReadLogSlice reads `lines` lines after `offset` of a deployment's operation
// log, together with the current total line count. A missing log is an empty
// result, not an error.
func (m *DeploymentManager) ReadLogSlice(ctx context.Context, id string, lines, offset int) (LogSlice, error) {
	if lines == 0 {
		lines = defaultReadLogLines
	}
	if offset < 0 {
		offset = 0
	}
	data, err := os.ReadFile(filepath.Join(m.logDirectory, id+".log"))
	if err != nil {
		return LogSlice{Lines: []string{}, Total: 0}, nil
	}
	raw := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	all := make([]string, 0, len(raw))
	for _, line := range raw {
		if line != "" {
			all = append(all, line)
		}
	}
	total := len(all)
	start := offset
	if start > total {
		start = total
	}
	end := start + lines
	if end < start {
		end = start
	}
	if end > total {
		end = total
	}
	window := make([]string, 0, end-start)
	window = append(window, all[start:end]...)
	return LogSlice{Lines: window, Total: total}, nil
}

// ContainerLogs is the runtime's own container log output.
type ContainerLogs struct {
	Lines   []string `json:"lines"`
	Missing bool     `json:"missing,omitempty"`
}

// ReadContainerLogs reads the most recent stdout/stderr of the backing
// container (not the platform-side operation log). Missing is true when the
// instance no longer exists.
func (m *DeploymentManager) ReadContainerLogs(ctx context.Context, id string, lines int, since string) (ContainerLogs, error) {
	if lines == 0 {
		lines = defaultContainerLogLines
	}
	result, err := m.driver.Logs(ctx, id, LogsOptions{Lines: lines, Since: since})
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
func (m *DeploymentManager) appendOperationLog(id, line string) {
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
