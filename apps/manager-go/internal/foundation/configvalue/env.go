// Package configvalue parses configuration defaults and environment overrides.
package configvalue

import (
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

// DurationFromEnv reads a positive millisecond environment override.
func DurationFromEnv(name string, fallback time.Duration) time.Duration {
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
