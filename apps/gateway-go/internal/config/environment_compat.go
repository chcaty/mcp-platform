package config

import (
	"os"
	"strconv"
	"strings"
)

func envTrimmed(key, fallback string) string {
	v := strings.TrimSpace(os.Getenv(key))
	if v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func envBool(key string) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	return v == "true" || v == "1" || v == "yes"
}

// envStrictTrue reports whether a variable is exactly "true" once trimmed.
//
// DEV_AUTH disables authentication, so it must not be enabled by a loose
// reading: the TypeScript Gateway read it as `env.DEV_AUTH?.trim() === "true"`
// and kept production behaviour for "1", "yes", "TRUE" or a quoted value.
// Accepting those here would let a production deployment drift into development
// mode with no other signal.
func envStrictTrue(key string) bool {
	return strings.TrimSpace(os.Getenv(key)) == "true"
}

func envIsFalse(key string) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	return v == "false" || v == "0" || v == "no"
}
