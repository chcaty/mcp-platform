package runtime

import (
	"context"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mcp-platform/contracts"
)

// internalURL joins a container base URL with the runtime's gateway path.
//
// A multi-endpoint manifest (runtime.endpoints with two or more entries)
// publishes the container base URL: the Gateway routes each declared endpoint
// itself, so appending one path would address only one of them. Everything else
// exposes base + GatewayPath(spec).
func internalURL(base string, spec contracts.McpRuntimeSpec) string {
	if len(spec.Endpoints) > 1 {
		return base
	}
	return base + GatewayPath(spec)
}

// splitLogLines splits captured output into non-empty lines, tolerating CRLF.
func splitLogLines(output string) []string {
	if output == "" {
		return nil
	}
	raw := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// logSink turns a nil OnLog callback into a no-op.
func logSink(onLog func(string)) func(string) {
	if onLog == nil {
		return func(string) {}
	}
	return onLog
}

// sleepContext sleeps for delay unless the context ends first. It reports
// whether the full delay elapsed.
func sleepContext(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// firstLine returns the first line of a captured stdout payload.
func firstLine(value string) string {
	if index := strings.IndexAny(value, "\r\n"); index >= 0 {
		return strings.TrimSpace(value[:index])
	}
	return strings.TrimSpace(value)
}

// truncateID shortens a container id for log output.
func truncateID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// intFromEnv reads a non-negative integer environment override.
func intFromEnv(name string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed < 0 {
		slog.Warn("ignoring invalid integer environment override", "name", name, "value", raw)
		return fallback
	}
	return parsed
}

// durationFromEnv reads a millisecond environment override.
func durationFromEnv(name string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed <= 0 {
		slog.Warn("ignoring invalid millisecond environment override", "name", name, "value", raw)
		return fallback
	}
	return time.Duration(parsed) * time.Millisecond
}
