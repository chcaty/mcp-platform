package bootstrap

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// clearControlTokenEnv removes every variable resolveControlToken reads.
func clearControlTokenEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"GATEWAY_CONTROL_TOKEN", "CONTROL_PLANE_TOKEN", "INTERNAL_SERVICE_TOKEN", "NODE_ENV",
	} {
		t.Setenv(key, "")
	}
}

// TestResolveControlTokenRefusesToFallBackInProduction pins the fix for a
// production deployment that started with the published development token: the
// Gateway snapshot and learned-resource endpoints were protected by a credential
// anybody can read from the source tree. The Node Manager throws for this
// (the removed apps/manager/src/bootstrap/config.ts), and the Go Manager used to log an
// error and carry on.
func TestResolveControlTokenRefusesToFallBackInProduction(t *testing.T) {
	clearControlTokenEnv(t)
	t.Setenv("NODE_ENV", "production")

	token, err := resolveControlToken()
	if !errors.Is(err, ErrMissingControlToken) {
		t.Fatalf("error = %v, want ErrMissingControlToken", err)
	}
	if token != "" {
		t.Fatalf("token = %q, want empty on failure", token)
	}
}

func TestResolveControlTokenAcceptsEveryConfiguredName(t *testing.T) {
	for _, key := range []string{"GATEWAY_CONTROL_TOKEN", "CONTROL_PLANE_TOKEN", "INTERNAL_SERVICE_TOKEN"} {
		t.Run(key, func(t *testing.T) {
			clearControlTokenEnv(t)
			t.Setenv("NODE_ENV", "production")
			t.Setenv(key, "  configured-token  ")

			token, err := resolveControlToken()
			if err != nil {
				t.Fatalf("resolveControlToken: %v", err)
			}
			if token != "configured-token" {
				t.Fatalf("token = %q, want the trimmed configured value", token)
			}
		})
	}
}

// TestResolveControlTokenPrecedence pins the documented order.
func TestResolveControlTokenPrecedence(t *testing.T) {
	clearControlTokenEnv(t)
	t.Setenv("GATEWAY_CONTROL_TOKEN", "gateway")
	t.Setenv("CONTROL_PLANE_TOKEN", "control-plane")
	t.Setenv("INTERNAL_SERVICE_TOKEN", "internal")

	token, err := resolveControlToken()
	if err != nil {
		t.Fatalf("resolveControlToken: %v", err)
	}
	if token != "gateway" {
		t.Fatalf("token = %q, want gateway", token)
	}
}

// TestResolveControlTokenUsesTheDevelopmentValueOutsideProduction keeps the
// documented local-development behaviour: the fallback exists, it is just never
// allowed in production.
func TestResolveControlTokenUsesTheDevelopmentValueOutsideProduction(t *testing.T) {
	clearControlTokenEnv(t)

	token, err := resolveControlToken()
	if err != nil {
		t.Fatalf("resolveControlToken outside production: %v", err)
	}
	if token != developmentControlToken {
		t.Fatalf("token = %q, want %q", token, developmentControlToken)
	}
}

// TestResolveRequestedPortMatchesTheNodeCli pins the port contract with the
// deployment templates.
//
// Both spellings the Node entry point accepts (`--port=8090` and `--port 8090`)
// must resolve, because Compose and Helm start the platform with the former: a Go
// Manager that only understood the spaced form would come up on the default port,
// so the container would listen where the Service does not route — a failure that
// looks like a crash-loop rather than a flag mismatch. A single dash is
// deliberately not accepted, exactly like `readArg` in the Node bootstrap.
func TestResolveRequestedPortMatchesTheNodeCli(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		env      map[string]string
		expected int
	}{
		{name: "the compose form", args: []string{"--port=8090"}, expected: 8090},
		{name: "a separated value", args: []string{"--port", "8092"}, expected: 8092},
		{name: "an invalid value falls back", args: []string{"--port=nonsense"}, expected: 8080},
		{name: "a single dash is not the CLI contract", args: []string{"-port=8091"}, expected: 8080},
		{name: "PORT", env: map[string]string{"PORT": "9000"}, expected: 9000},
		{name: "MANAGER_PORT", env: map[string]string{"MANAGER_PORT": "9001"}, expected: 9001},
		{name: "the flag wins over the environment", args: []string{"--port=8090"}, env: map[string]string{"PORT": "9000"}, expected: 8090},
		{name: "the default", expected: 8080},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			original := os.Args
			os.Args = append([]string{"manager"}, testCase.args...)
			t.Cleanup(func() { os.Args = original })
			for _, key := range []string{"PORT", "MANAGER_PORT"} {
				t.Setenv(key, testCase.env[key])
			}
			if port := resolveRequestedPort(); port != testCase.expected {
				t.Fatalf("port = %d, want %d", port, testCase.expected)
			}
		})
	}
}

// TestLoadReadsThePlatformEnvFile pins the Manager's half of the shared
// deployment contract: `<PLATFORM_ROOT>/.env` is read before any other variable,
// an explicitly set variable wins, and a malformed file is fatal.
//
// The parser moved to packages/go-contracts/envfile so the Gateway reads the same
// file with the same rules; this test is what keeps the Manager's call site
// honest.
func TestLoadReadsThePlatformEnvFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte(strings.Join([]string{
		"# the deployment's shared configuration",
		"MCP_SOURCES_DIR=" + filepath.Join(root, "sources"),
		"export ENABLE_SOURCE_MCP=true",
		"REGISTRY_PORT=5050",
		"",
	}, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PLATFORM_ROOT", root)
	t.Setenv("MCP_SOURCES_DIR", "")
	t.Setenv("ENABLE_SOURCE_MCP", "")
	t.Setenv("REGISTRY_PORT", "")
	if err := os.Unsetenv("REGISTRY_PORT"); err != nil {
		t.Fatal(err)
	}
	if err := os.Unsetenv("MCP_SOURCES_DIR"); err != nil {
		t.Fatal(err)
	}
	if err := os.Unsetenv("ENABLE_SOURCE_MCP"); err != nil {
		t.Fatal(err)
	}

	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.McpSourcesDir != filepath.Join(root, "sources") {
		t.Errorf("McpSourcesDir = %q, want the value from the env file", loaded.McpSourcesDir)
	}
	if loaded.RegistryPort != 5050 {
		t.Errorf("RegistryPort = %d, want the value from the env file", loaded.RegistryPort)
	}

	// An explicit variable wins over the file.
	t.Setenv("MCP_SOURCES_DIR", filepath.Join(root, "explicit"))
	t.Setenv("REGISTRY_PORT", "5051")
	explicit, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if explicit.McpSourcesDir != filepath.Join(root, "explicit") {
		t.Errorf("McpSourcesDir = %q, want the explicit value to win", explicit.McpSourcesDir)
	}
	if explicit.RegistryPort != 5051 {
		t.Errorf("RegistryPort = %d, want the explicit value to win", explicit.RegistryPort)
	}

	// A malformed file is fatal, exactly like the Node entry point re-throwing
	// anything that is not ENOENT.
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, ".env"), []byte("NOT AN ASSIGNMENT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PLATFORM_ROOT", broken)
	if _, err := Load(); err == nil {
		t.Fatal("a malformed .env must fail the load")
	}
}
