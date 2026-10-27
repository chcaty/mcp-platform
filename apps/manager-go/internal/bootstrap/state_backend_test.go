package bootstrap

import (
	"context"
	"path/filepath"
	"testing"
)

// TestInitializeSelectsBackendFromDataBackend pins the backend switch.
//
// The Go Manager opened PostgreSQL whenever DATABASE_URL was set, ignoring
// DATA_BACKEND. A deployment that keeps the documented default
// (DATA_BACKEND=json) while pointing DATABASE_URL at the database the *Gateway*
// shares would then read and write the platform configuration, catalog,
// deployments and builds in PostgreSQL — every file-backed server, repository
// and deployment vanishes from the Console with no error anywhere.
func TestInitializeSelectsBackendFromDataBackend(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	t.Run("json with a DATABASE_URL stays on files", func(t *testing.T) {
		t.Setenv("NODE_ENV", "")
		t.Setenv("DATA_BACKEND", "json")
		config := &Config{
			DataBackend:        "json",
			DatabaseURL:        "postgres://user:pass@127.0.0.1:1/never-connected",
			DataDir:            dir,
			PlatformConfigPath: filepath.Join(dir, "platform.json"),
			AuditLogPath:       filepath.Join(dir, "audit.jsonl"),
		}
		state, err := Initialize(ctx, StateOptions{Config: config})
		if err != nil {
			t.Fatalf("Initialize: %v", err)
		}
		t.Cleanup(func() { _ = state.Close() })
		if state.Database != nil {
			t.Fatal("the json backend must not open PostgreSQL")
		}
		if state.ConfigStore == nil || state.AuditStore == nil {
			t.Fatal("the json backend must still provide a config and audit store")
		}
		// The file backend is live: a write is readable back.
		if err := state.ConfigStore.SetAccessGrants(ctx, nil); err != nil {
			t.Fatalf("SetAccessGrants through the file store: %v", err)
		}
	})

	t.Run("postgres without a DATABASE_URL fails", func(t *testing.T) {
		t.Setenv("NODE_ENV", "")
		t.Setenv("DATA_BACKEND", "postgres")
		config := &Config{DataBackend: "postgres", DataDir: dir}
		if _, err := Initialize(ctx, StateOptions{Config: config, RequireDatabase: true}); err == nil {
			t.Fatal("DATA_BACKEND=postgres without DATABASE_URL must fail, as the TypeScript throws")
		}
	})
}
