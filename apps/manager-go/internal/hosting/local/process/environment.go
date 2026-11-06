package process

import (
	"log/slog"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/mcp-platform/contracts/envfile"
)

// Only the supervisor assigns this marker, after comparing the reusable spec.
const processOwnerEnv = "MCP_PLATFORM_LOCAL_PROCESS_OWNER"

// environment builds the child environment: a safe subset of the host
// environment, then the manifest environment, then supervisor-owned runtime
// values. Priority is low to high, so the child can never be told to bind a port
// other than the one it was health-gated on.
func (p *Supervisor) environment(spec Spec, extra map[string]string, directory string, port int) []string {
	values := make(map[string]string)
	// Priority, low to high, mirroring the Node supervisor: safe host subset and
	// explicit inheritEnv, then the env file, then the manifest environment, then
	// supervisor-owned runtime values last.
	inherited := append([]string(nil), localInheritedEnvironmentKeys...)
	inherited = append(inherited, spec.InheritEnv...)
	seen := make(map[string]bool, len(inherited))
	for _, key := range inherited {
		key = strings.TrimSpace(key)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		if value, ok := os.LookupEnv(key); ok {
			values[key] = value
		}
	}
	// A malformed env file is reported and skipped rather than silently ignored:
	// the child would otherwise start with none of the variables the operator
	// wrote down, and the failure would surface as a confusing runtime error.
	if fileValues, err := envfile.EnvFile(spec.EnvFile); err != nil {
		slog.Warn("[local-process] ignoring an unreadable env file", "service", spec.ServiceID,
			"path", spec.EnvFile, "error", err)
	} else {
		for key, value := range fileValues {
			values[key] = value
		}
	}
	for key, value := range spec.Env {
		values[key] = value
	}
	for key, value := range extra {
		values[key] = value
	}
	delete(values, processOwnerEnv)
	values["PORT"] = strconv.Itoa(port)
	values["MCP_PORT"] = strconv.Itoa(port)

	replacer := strings.NewReplacer("${PORT}", values["PORT"], "${PLUGIN_ROOT}", directory)
	keys := slices.Sorted(maps.Keys(values))
	environment := make([]string, 0, len(keys))
	for _, key := range keys {
		// Resolve placeholders after merging so manifest and env-file values use
		// the selected port and the absolute source directory.
		value := replacer.Replace(values[key])
		environment = append(environment, key+"="+value)
	}
	return environment
}

// --- helpers ---

// localInheritedEnvironmentKeys is the safe subset of the host environment a
// supervised child inherits.
var localInheritedEnvironmentKeys = []string{
	"PATH", "HOME", "LANG", "LC_ALL", "SSL_CERT_FILE", "SSL_CERT_DIR",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "TMPDIR", "TEMP", "TMP", "USER", "SHELL",
}

// replaceRuntimeValues substitutes ${PORT} and ${PLUGIN_ROOT} in a start command
// and forces the value after `--port`, so a declared port placeholder can never
// disagree with the port the child was health-gated on.
func replaceRuntimeValues(values []string, directory string, port int) []string {
	replaced := make([]string, len(values))
	for index, value := range values {
		value = strings.ReplaceAll(value, "${PORT}", strconv.Itoa(port))
		value = strings.ReplaceAll(value, "${PLUGIN_ROOT}", directory)
		replaced[index] = value
	}
	for index, value := range replaced {
		if value == "--port" && index+1 < len(replaced) {
			replaced[index+1] = strconv.Itoa(port)
			break
		}
	}
	return replaced
}

// equalStrings reports whether two string slices are equal.
func equalStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
