package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLoadReadsThePlatformEnvFile pins the Gateway's half of the shared
// deployment contract.
//
// Both Node entry points call `loadEnvFile(resolve(PLATFORM_ROOT, ".env"))`
// before they read any other variable, and the documented deployment method is
// exactly that: a `.env` plus PLATFORM_ROOT. The Go Gateway ignored the file
// entirely, so such a deployment came up with none of its control-plane
// settings — with no error, since every one of them has a default.
func TestLoadReadsThePlatformEnvFile(t *testing.T) {
	root := t.TempDir()
	envFile := filepath.Join(root, ".env")
	if err := os.WriteFile(envFile, []byte(strings.Join([]string{
		"# the deployment's shared configuration",
		"GATEWAY_CONTROL_ADDRESS=http://control.internal:8080",
		"export GATEWAY_PUBLIC_BASE_URL=https://gateway.example.test",
		"",
	}, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	clearConfigEnv(t)
	t.Setenv("PLATFORM_ROOT", root)
	// clearConfigEnv marks the variables it knows about as *set to empty*, and an
	// empty-but-set variable wins over the file — exactly like
	// `process.loadEnvFile`. Unset them so the file is the only source here.
	for _, key := range []string{"GATEWAY_CONTROL_ADDRESS", "GATEWAY_PUBLIC_BASE_URL"} {
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}

	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.ControlAddress != "http://control.internal:8080" {
		t.Errorf("ControlAddress = %q, want the value from the env file", loaded.ControlAddress)
	}
	if loaded.PublicBaseURL != "https://gateway.example.test" {
		t.Errorf("PublicBaseURL = %q, want the exported value from the env file", loaded.PublicBaseURL)
	}

	// An explicitly set variable wins over the file, exactly like
	// `process.loadEnvFile` and `--env-file`.
	t.Setenv("GATEWAY_CONTROL_ADDRESS", "http://explicit.internal:8080")
	explicit, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if explicit.ControlAddress != "http://explicit.internal:8080" {
		t.Errorf("ControlAddress = %q, want the explicit value to win", explicit.ControlAddress)
	}
}

// TestLoadRejectsAMalformedEnvFile pins the failure mode.
//
// The Node entry point re-throws anything that is not ENOENT, and starting with a
// half-read configuration is worse than not starting: the operator gets one clear
// error instead of a service that silently uses defaults.
func TestLoadRejectsAMalformedEnvFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("NOT AN ASSIGNMENT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PLATFORM_ROOT", root)
	clearConfigEnv(t)
	if _, err := Load(); err == nil {
		t.Fatal("a malformed .env must fail the load")
	}

	// A missing file is not an error.
	t.Setenv("PLATFORM_ROOT", t.TempDir())
	if _, err := Load(); err != nil {
		t.Fatalf("a missing .env must be tolerated: %v", err)
	}
}
