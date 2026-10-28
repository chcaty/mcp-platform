package bootstrap

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mcp-platform/manager/internal/foundation/configvalue"
)

// resolveDataBackend reads DATA_BACKEND. Anything that is not "postgres" keeps
// the file backend, matching the Node.js `=== "postgres" ? ... : "json"` check.
func resolveDataBackend() string {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("DATA_BACKEND")), "postgres") {
		return "postgres"
	}
	return "json"
}

// commaSeparated splits a comma-separated list, dropping blank items and
// returning nil for an empty value. Mirrors commaSeparated in bootstrap/config.ts.
func commaSeparated(raw string) []string {
	items := make([]string, 0, 4)
	for _, item := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			items = append(items, trimmed)
		}
	}
	if len(items) == 0 {
		return nil
	}
	return items
}

// ErrMissingControlToken reports a production deployment with no control
// credential. It is a startup failure, not a warning: the Gateway snapshot and
// learned-resource endpoints are the control plane, and a fallback token is a
// published credential.
var ErrMissingControlToken = errors.New(
	"GATEWAY_CONTROL_TOKEN is required in production: the Gateway snapshot and learned-resource endpoints must not be reachable unauthenticated")

// resolveControlToken applies the GATEWAY_CONTROL_TOKEN > CONTROL_PLANE_TOKEN >
// INTERNAL_SERVICE_TOKEN precedence, falling back to the development value.
//
// A production deployment without a control token must not start: the
// development token is a published constant, so continuing would leave the
// control endpoints protected by a credential everybody knows. This mirrors the
// `throw new Error("GATEWAY_CONTROL_TOKEN is required in production...")` in
// the removed apps/manager/src/bootstrap/config.ts.
func resolveControlToken() (string, error) {
	controlToken := configvalue.FirstNonEmpty(
		strings.TrimSpace(os.Getenv("GATEWAY_CONTROL_TOKEN")),
		strings.TrimSpace(os.Getenv("CONTROL_PLANE_TOKEN")),
		strings.TrimSpace(os.Getenv("INTERNAL_SERVICE_TOKEN")),
	)
	if controlToken != "" {
		return controlToken, nil
	}
	if isProduction() {
		return "", ErrMissingControlToken
	}
	slog.Warn("no control token configured; using the development value; do not use outside local development",
		"token", developmentControlToken)
	return developmentControlToken, nil
}

// RequestedPort is the HTTP port the Manager was asked to listen on, before
// any availability fallback.
//
// It is exported for the `healthcheck` subcommand, but only as its fallback: the
// probe normally reads the port the running server published after binding (see
// BoundPortPath), because the requested port is not necessarily the bound one —
// Load() falls back to ports.Select when it is taken. This is
// used when no published port exists yet (the server is not up, or an older
// build) and re-resolving the --port/PORT/MANAGER_PORT precedence is the best
// answer available.
func RequestedPort() int { return resolveRequestedPort() }

// resolveRequestedPort reads --port, then PORT, then MANAGER_PORT (the
// pre-consolidation name), then the 8080 default.
func resolveRequestedPort() int {
	if raw, ok := flagValue("port"); ok {
		if port, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil {
			return port
		}
	}
	for _, key := range []string{"PORT", "MANAGER_PORT"} {
		if raw := strings.TrimSpace(os.Getenv(key)); raw != "" {
			if port, err := strconv.Atoi(raw); err == nil {
				return port
			}
		}
	}
	return 8080
}

// resolveRoot resolves the platform root from PLATFORM_ROOT, then the working
// directory.
func resolveRoot() string {
	root := strings.TrimSpace(os.Getenv("PLATFORM_ROOT"))
	if root == "" {
		workingDirectory, err := os.Getwd()
		if err != nil {
			slog.Warn("could not determine the working directory; using .", "error", err)
			return "."
		}
		root = workingDirectory
	}
	return resolvePath(".", root)
}

// resolvePath resolves value against base the way Node's path.resolve does: an
// absolute value is cleaned, a relative one is joined to base.
func resolvePath(base, value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		value = "."
	}
	if filepath.IsAbs(value) {
		return filepath.Clean(value)
	}
	if base == "" {
		base = "."
	}
	return filepath.Clean(filepath.Join(base, value))
}

// resolveDataDir resolves the state/data directory: MCP_DATA_DIR, then
// <root>/data. It is one function so the server's configuration and the
// bound-port file the health probe reads cannot disagree about where the state
// directory is.
func resolveDataDir(root string) string {
	return resolvePath(root, configvalue.FirstNonEmpty(strings.TrimSpace(os.Getenv("MCP_DATA_DIR")), filepath.Join(root, "data")))
}

// envBool reports whether a switch is set to a truthy value.
func envBool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "true", "1", "yes":
		return true
	}
	return false
}

// envIsFalse reports whether a switch is explicitly disabled.
func envIsFalse(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "false", "0", "no":
		return true
	}
	return false
}

// resolveAuditRetentionDays clamps AUDIT_RETENTION_DAYS the way
// resolveAuditRetentionDays() does: empty or invalid input keeps the default, a
// negative value is rejected and 0 means "keep everything".
func resolveAuditRetentionDays(raw string) int {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultAuditRetentionDays
	}
	parsed, err := strconv.Atoi(trimmed)
	if err != nil || parsed < 0 {
		return defaultAuditRetentionDays
	}
	return parsed
}

// parseGatewayNodes parses GATEWAY_NODES, a comma-separated list of Gateway base
// URLs optionally labeled as `label=http://host:port`. Labels are dropped: the
// configuration carries the addresses the Manager probes.
func parseGatewayNodes(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	nodes := make([]string, 0, 4)
	for _, part := range strings.Split(trimmed, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		address := part
		if equal := strings.IndexByte(part, '='); equal > 0 {
			label := strings.TrimSpace(part[:equal])
			if label != "" && !strings.Contains(label, "/") {
				address = strings.TrimSpace(part[equal+1:])
			}
		}
		if address == "" {
			continue
		}
		nodes = append(nodes, address)
	}
	if len(nodes) == 0 {
		return nil
	}
	return nodes
}

// flagValue reads `--name=value` or `--name value` from the process arguments.
func flagValue(name string) (string, bool) {
	prefix := "--" + name + "="
	arguments := os.Args
	for index, argument := range arguments {
		if strings.HasPrefix(argument, prefix) {
			return argument[len(prefix):], true
		}
		if argument == "--"+name && index+1 < len(arguments) {
			return arguments[index+1], true
		}
	}
	return "", false
}

// hasFlag reports whether a bare `--name` switch was passed.
func hasFlag(name string) bool {
	for _, argument := range os.Args {
		if argument == "--"+name {
			return true
		}
	}
	return false
}

// isProduction mirrors the Node.js `production` flag: NODE_ENV=production, or a
// binary that was deployed from a build output directory.
func isProduction() bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("NODE_ENV")), "production") {
		return true
	}
	executable, err := os.Executable()
	if err != nil {
		return false
	}
	return strings.Contains(executable, "/dist/") || strings.Contains(executable, `\dist\`)
}
