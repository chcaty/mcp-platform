package config

import (
	"fmt"
	"strconv"
	"strings"
)

// This file implements the Gateway's command-line overrides.
//
// Before it existed the Go Gateway read only the environment, so the documented
// Node invocation — `node dist/main.js --port=9000` — was *silently* ignored and
// both replicas of a multi-replica deployment bound 8090. The Node Gateway takes
// four arguments (the removed apps/gateway/src/main.ts):
//
//	--port    → requestedPort  ?? GATEWAY_PORT           ?? 8090
//	--control → controlAddress ?? GATEWAY_CONTROL_ADDRESS ?? http://127.0.0.1:8080
//	--lkg     → lkgPath        ?? GATEWAY_LKG_PATH        ?? data/gateway-routes-lkg.json
//	--audit   → auditPath      ?? GATEWAY_AUDIT_PATH      ?? data/audit-gateway.jsonl
//
// All four are supported here, because supporting only --port would leave the
// other three just as silently ignored.

// flagValue resolves one argument the way the Node gateway's `argument()` helper
// does:
//
//   - the inline `--name=value` form wins and is searched first across all args;
//   - otherwise the value after an exact `--name` is used;
//   - a trailing `--name` with nothing after it counts as *absent*, because
//     Node's `process.argv[index + 1]` is undefined there and the `??` falls
//     through to the environment.
func flagValue(args []string, name string) (string, bool) {
	prefix := "--" + name + "="
	for _, arg := range args {
		if strings.HasPrefix(arg, prefix) {
			return strings.TrimPrefix(arg, prefix), true
		}
	}
	for index, arg := range args {
		if arg == "--"+name && index+1 < len(args) {
			return args[index+1], true
		}
	}
	return "", false
}

// applyArgs overlays the command-line arguments on an already environment-loaded
// configuration.
func applyArgs(c *Config, args []string) error {
	if raw, ok := flagValue(args, "port"); ok {
		port, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || port < 1 || port > 65535 {
			// Deliberately stricter than Node, which does `Number("abc")` → NaN and
			// then hands the port selector a NaN: a bad flag is a caller mistake, and
			// binding the default port instead would hide it.
			return fmt.Errorf("invalid --port %q: must be an integer between 1 and 65535", raw)
		}
		c.Port = port
	}

	// Blank values are ignored rather than applied: nobody means "use an empty
	// control address / path", and Node's `?? ` would happily accept "".
	setString := func(name string, target *string) {
		if value, ok := flagValue(args, name); ok && strings.TrimSpace(value) != "" {
			*target = value
		}
	}
	setString("control", &c.ControlAddress)
	setString("lkg", &c.LKGPath)
	setString("audit", &c.AuditPath)
	return nil
}
