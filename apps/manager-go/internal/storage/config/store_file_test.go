package config

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

// TestFileConfigStoreSeedsAndPersists covers the DATA_BACKEND=json default: with
// only a PostgreSQL implementation, PUT /api/servers/:id answered 503 and a
// default deployment could not register a server at all.
func TestFileConfigStoreSeedsAndPersists(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "config", "platform.json")
	store := NewFile(path)

	seeded, err := store.Load(ctx)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(seeded.MCPServers) != 0 || len(seeded.AccessGrants) == 0 {
		t.Fatalf("seeded config = %+v, want the platform default", seeded)
	}
	// A missing file is created, so the next start reads a real document.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %v, want 0600", info.Mode().Perm())
	}

	// The on-disk form is the one the TypeScript store writes: two-space
	// indentation and a trailing newline, so one file stays readable by both.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.HasSuffix(string(raw), "\n") || !strings.Contains(string(raw), "\n  \"") {
		t.Fatalf("file is not indented like the TypeScript document:\n%s", raw)
	}

	if err := store.SetServer(ctx, "srv-1", contracts.McpServerConfig{
		DisplayName: "One", URL: "http://one/mcp", Transport: "http", Enabled: true, Expose: true,
	}); err != nil {
		t.Fatalf("SetServer: %v", err)
	}
	if err := store.SetDownstreamAuth(ctx, "srv-1", &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "env:TOKEN"}); err != nil {
		t.Fatalf("SetDownstreamAuth: %v", err)
	}

	// A second store over the same file sees the persisted state.
	reloaded, err := NewFile(path).Load(ctx)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.MCPServers["srv-1"].DisplayName != "One" {
		t.Fatalf("server not persisted: %+v", reloaded.MCPServers)
	}
	if reloaded.DownstreamAuth["srv-1"] == nil || reloaded.DownstreamAuth["srv-1"].SecretRef != "env:TOKEN" {
		t.Fatalf("downstream auth not persisted: %+v", reloaded.DownstreamAuth)
	}

	// Get hands out a copy: mutating it must not change the store.
	snapshot := store.Get()
	snapshot.MCPServers["srv-1"] = contracts.McpServerConfig{DisplayName: "mutated"}
	if store.Get().MCPServers["srv-1"].DisplayName != "One" {
		t.Fatal("Get must return a deep copy")
	}

	if err := store.DeleteServer(ctx, "srv-1"); err != nil {
		t.Fatalf("DeleteServer: %v", err)
	}
	final, err := NewFile(path).Load(ctx)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, ok := final.MCPServers["srv-1"]; ok {
		t.Fatal("deleted server is still present")
	}
}
