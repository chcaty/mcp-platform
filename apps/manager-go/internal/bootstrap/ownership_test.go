package bootstrap

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/mcp-platform/manager/internal/ownership"
)

func TestInitializeRejectsSharedWritableFiles(t *testing.T) {
	for _, resource := range []string{"data", "configuration", "snapshot"} {
		t.Run(resource, func(t *testing.T) {
			firstConfig, secondConfig := fileStateConfig(t), fileStateConfig(t)
			switch resource {
			case "data":
				secondConfig.DataDir = firstConfig.DataDir
			case "configuration":
				secondConfig.PlatformConfigPath = firstConfig.PlatformConfigPath
			case "snapshot":
				secondConfig.GatewaySnapshotPath = firstConfig.GatewaySnapshotPath
			}
			first, err := Initialize(context.Background(), StateOptions{Config: firstConfig})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = first.Close() })
			if second, err := Initialize(context.Background(), StateOptions{Config: secondConfig}); !errors.Is(err, ownership.ErrInUse) {
				if second != nil {
					_ = second.Close()
				}
				t.Fatalf("another Manager using the same %s: %v", resource, err)
			}
			if err := first.Close(); err != nil {
				t.Fatal(err)
			}
			second, err := Initialize(context.Background(), StateOptions{Config: secondConfig})
			if err != nil {
				t.Fatalf("restart after closing the first Manager: %v", err)
			}
			t.Cleanup(func() { _ = second.Close() })
		})
	}
}

func TestFailedInitializeReleasesFileOwnership(t *testing.T) {
	config := fileStateConfig(t)
	config.DataBackend = DataBackendPostgres
	if state, err := Initialize(context.Background(), StateOptions{Config: config, RequireDatabase: true}); err == nil {
		_ = state.Close()
		t.Fatal("PostgreSQL without a URL must fail")
	}
	config.DataBackend = "json"
	state, err := Initialize(context.Background(), StateOptions{Config: config})
	if err != nil {
		t.Fatalf("failed startup leaked ownership: %v", err)
	}
	t.Cleanup(func() { _ = state.Close() })
}

func fileStateConfig(t *testing.T) *Config {
	t.Helper()
	dir := t.TempDir()
	return &Config{
		DataBackend: "json", DataDir: dir,
		PlatformConfigPath:  filepath.Join(dir, "config", "platform.json"),
		GatewaySnapshotPath: filepath.Join(dir, "snapshot.json"),
		AuditLogPath:        filepath.Join(dir, "audit.jsonl"),
	}
}
