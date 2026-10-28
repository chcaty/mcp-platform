package config

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/testfixture/pgwire"
)

// ---------------------------------------------------------------------------
// fakePG: a minimal in-memory PostgreSQL server.
//
// The stores under test talk to PostgreSQL through *pgxpool.Pool, which is a
// concrete type with no injection point, so the only way to exercise the
// database paths without a live server is to speak the wire protocol. This fake
// accepts pgx connections over an in-memory pipe (net.Pipe — no sockets, no
// network) and answers the handful of statements the stores issue.
//
// It runs the client in pgx.QueryExecModeSimpleProtocol mode, so every
// statement arrives as one Query ('Q') message with the arguments interpolated
// by pgx's own sanitizer (a []byte argument becomes the bytea literal
// '\x<hex>'). That keeps the fake to a few message types while still running the
// production Go code unchanged.
// ---------------------------------------------------------------------------

func newFakeConfigStore(t *testing.T) (*Store, *pgwire.Server) {
	t.Helper()
	fake := pgwire.New()
	return NewPostgres(fake.Pool(t)), fake
}

func mustLoadConfig(t *testing.T, store *Store) *contracts.PlatformConfig {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	config, err := store.Load(ctx)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if config == nil {
		t.Fatal("Load returned a nil config")
	}
	return config
}

func mustSetServer(t *testing.T, store *Store, id string, server contracts.McpServerConfig) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := store.SetServer(ctx, id, server); err != nil {
		t.Fatalf("SetServer(%q): %v", id, err)
	}
}

func testServer(displayName string) contracts.McpServerConfig {
	return contracts.McpServerConfig{
		DisplayName: displayName,
		Transport:   "http",
		URL:         "http://" + strings.ToLower(displayName) + ".mcp.svc:8080",
		Enabled:     true,
		Expose:      true,
	}
}

// lastPersistedConfig decodes the platform_config payload of the most recent
// write, i.e. exactly the bytes the store sent to PostgreSQL.
func lastPersistedConfig(t *testing.T, fake *pgwire.Server) *contracts.PlatformConfig {
	t.Helper()
	payload := fake.Config()
	if len(payload) == 0 {
		t.Fatal("no platform_config row was written")
	}
	var config contracts.PlatformConfig
	if err := json.Unmarshal(payload, &config); err != nil {
		t.Fatalf("persisted payload is not valid JSON: %v (%s)", err, payload)
	}
	return &config
}
