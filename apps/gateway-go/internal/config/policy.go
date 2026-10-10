package config

import (
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
)

// admissionModeFromEnv resolves GATEWAY_ADMISSION_MODE the way
// admissionFromEnv() in the removed apps/gateway/src/admission.ts does: only the exact
// values "observe" and "enforce" (case-insensitive) enable the feature, and
// anything else — a typo included — falls back to "off" rather than starting to
// reject calls. Unlike Node, the ignored value is named in a warning.
func admissionModeFromEnv() string {
	declared := strings.ToLower(strings.TrimSpace(os.Getenv("GATEWAY_ADMISSION_MODE")))
	switch declared {
	case "", "off":
		return "off"
	case "observe", "enforce":
		return declared
	}
	slog.Warn("ignoring GATEWAY_ADMISSION_MODE: only observe and enforce enable admission control",
		"value", declared, "using", "off")
	return "off"
}

// firstNonZeroInt returns the first non-zero value, or the last one when every
// value is zero. It reads a renamed variable under both its current and former
// name without inventing a default.
func firstNonZeroInt(values ...int) int {
	for _, value := range values {
		if value != 0 {
			return value
		}
	}
	if len(values) == 0 {
		return 0
	}
	return values[len(values)-1]
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func normalizePublicBaseURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		fmt.Fprintf(os.Stderr, "[gateway] ignoring invalid GATEWAY_PUBLIC_BASE_URL %q\n", raw)
		return ""
	}
	return strings.TrimRight(raw, "/")
}

func parseHostRoutes(raw string) map[string]string {
	m := make(map[string]string)
	if raw == "" {
		return m
	}
	for _, pair := range strings.Split(raw, ",") {
		pair = strings.TrimSpace(pair)
		host, serverID, ok := strings.Cut(pair, "=")
		host = strings.TrimSpace(host)
		serverID = strings.TrimSpace(serverID)
		if ok && host != "" && serverID != "" {
			m[strings.ToLower(host)] = serverID
		}
	}
	return m
}
