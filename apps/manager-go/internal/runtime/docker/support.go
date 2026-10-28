package docker

import (
	"log/slog"
	"os"
	"strconv"
	"strings"
)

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
