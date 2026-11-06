package bootstrap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mcp-platform/manager/internal/ownership"
)

func TestInitializeImportsLegacyFilesOnlyToDefaultPaths(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		customData, customConfig bool
	}{
		{name: "default paths"},
		{name: "custom data", customData: true},
		{name: "custom configuration", customConfig: true},
		{name: "both custom", customData: true, customConfig: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := legacyStateConfig(t)
			if tc.customData {
				config.DataDir = filepath.Join(config.PlatformRoot, "custom-data")
			}
			if tc.customConfig {
				config.PlatformConfigPath = filepath.Join(config.PlatformRoot, "custom-config", "platform.json")
			}
			activeFiles := []string{"services.json", "tool-publications.json", "local-runtime-configs.json"}
			for _, name := range activeFiles {
				legacyFile(t, config, filepath.Join("data", name), "{\"legacy\":true}")
			}
			oldAccounts := legacyFile(t, config, "data/platform-accounts.json", "retired accounts")
			const platformConfig = `{"mcpServers":{"legacy":{"transport":"http","url":"http://legacy/mcp"}}}`
			legacyFile(t, config, "config/platform.json", platformConfig)
			state, err := Initialize(context.Background(), StateOptions{Config: config})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = state.Close() })
			for _, name := range activeFiles {
				assertLegacyImport(t, filepath.Join(config.DataDir, name), !tc.customData, "{\"legacy\":true}")
			}
			assertLegacyImport(t, oldAccounts, true, "retired accounts")
			assertLegacyImport(t, filepath.Join(config.DataDir, "platform-accounts.json"), false, "")
			if _, imported := state.ConfigStore.Get().MCPServers["legacy"]; imported == tc.customConfig {
				t.Errorf("legacy configuration import = %v, custom path = %v", imported, tc.customConfig)
			}
			if !tc.customConfig {
				assertLegacyImport(t, config.PlatformConfigPath, true, platformConfig)
			}
		})
	}
}

func TestLegacyImportPreservesExistingStateAndSource(t *testing.T) {
	config := legacyStateConfig(t)
	legacyPath := legacyFile(t, config, "data/services.json", "{\"legacy\":true}")
	destination := filepath.Join(config.DataDir, "services.json")
	writeLegacyFixture(t, destination, "{\"current\":true}")
	state, err := Initialize(context.Background(), StateOptions{Config: config})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	assertLegacyImport(t, destination, true, "{\"current\":true}")
	assertLegacyImport(t, legacyPath, true, "{\"legacy\":true}")
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	state, err = Initialize(context.Background(), StateOptions{Config: config})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	assertLegacyImport(t, destination, true, "{\"current\":true}")
}

func TestRejectedManagerCannotImportLegacyState(t *testing.T) {
	config := legacyStateConfig(t)
	state, err := Initialize(context.Background(), StateOptions{Config: config})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	legacyFile(t, config, "data/services.json", "{\"legacy\":true}")
	second, err := Initialize(context.Background(), StateOptions{Config: config})
	if second != nil {
		_ = second.Close()
	}
	if !errors.Is(err, ownership.ErrInUse) {
		t.Fatalf("second Manager = %v, want ErrInUse", err)
	}
	assertLegacyImport(t, filepath.Join(config.DataDir, "services.json"), false, "")
}

func TestFailedLegacyImportReleasesOwnershipForRetry(t *testing.T) {
	config := legacyStateConfig(t)
	source := filepath.Join(config.PlatformRoot, "apps", "manager-go", "data", "services.json")
	if err := os.MkdirAll(source, 0o700); err != nil {
		t.Fatal(err)
	}
	state, err := Initialize(context.Background(), StateOptions{Config: config})
	if state != nil {
		_ = state.Close()
	}
	if err == nil {
		t.Fatal("a directory at a legacy document path must fail startup")
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	writeLegacyFixture(t, source, "{\"legacy\":true}")
	state, err = Initialize(context.Background(), StateOptions{Config: config})
	if err != nil {
		t.Fatalf("retry after fixing the source: %v", err)
	}
	t.Cleanup(func() { _ = state.Close() })
	assertLegacyImport(t, filepath.Join(config.DataDir, "services.json"), true, "{\"legacy\":true}")
}

func legacyStateConfig(t *testing.T) *Config {
	t.Helper()
	config := fileStateConfig(t)
	config.PlatformRoot = t.TempDir()
	config.DataDir = filepath.Join(config.PlatformRoot, "data")
	config.PlatformConfigPath = filepath.Join(config.PlatformRoot, "config", "platform.json")
	config.GatewaySnapshotPath = filepath.Join(config.DataDir, "snapshot.json")
	config.AuditLogPath = filepath.Join(config.DataDir, "audit.jsonl")
	return config
}

func legacyFile(t *testing.T, config *Config, relative, body string) string {
	t.Helper()
	path := filepath.Join(config.PlatformRoot, "apps", "manager-go", relative)
	writeLegacyFixture(t, path, body)
	return path
}

func writeLegacyFixture(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertLegacyImport(t *testing.T, path string, wantExists bool, want string) {
	t.Helper()
	body, err := os.ReadFile(path)
	if !wantExists {
		if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("unexpected import at %s: %q, %v", path, body, err)
		}
		return
	}
	if err != nil || string(body) != want {
		t.Errorf("import at %s = %q, %v; want %q", path, body, err, want)
	}
}
