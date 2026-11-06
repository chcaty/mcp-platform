// Package config persists the platform configuration independently of connection ownership.
package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/contracts"
)

// Store manages the platform configuration.
//
// Backends, exactly as the removed apps/manager/src/config-store.ts:
//   - file: one JSON document (the `DATA_BACKEND=json` default);
//   - PostgreSQL: the single row `mcp_platform.platform_config(id=1, payload)`.
//
// The API surface is identical and the backend is chosen at construction, so
// neither the HTTP layer nor the control plane knows which one is in use.
type Store struct {
	pool  *pgxpool.Pool
	path  string
	mu    sync.RWMutex
	value *contracts.PlatformConfig

	// saveMu serialises persistence so two concurrent mutations cannot
	// interleave their writes and leave an older document on disk.
	saveMu sync.Mutex
}

// NewPostgres creates a config store backed by PostgreSQL.
func NewPostgres(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// NewFile creates a config store backed by one JSON document.
//
// It is the `DATA_BACKEND=json` backend, and without it a default deployment
// could not register a server at all: PUT /api/servers/:id answered 503 because
// the only implementation was the PostgreSQL one.
func NewFile(path string) *Store {
	return &Store{path: path}
}

// Load reads the platform config from the database.
//
// The column is `payload`, matching the Node.js implementation — a database
// created by either implementation therefore stays readable by the other. An
// older Go build used `config`; that name is still read as a fallback so a
// developer's leftover database is not reported as empty, but every write goes
// to `payload`.
func (cs *Store) Load(ctx context.Context) (*contracts.PlatformConfig, error) {
	cs.saveMu.Lock()
	defer cs.saveMu.Unlock()
	configJSON, err := cs.readPayload(ctx)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("read platform config: %w", err)
		}
		// No row (or no file) yet — create the default.
		defaultCfg := defaultPlatformConfig()
		data, encodeErr := cs.encode(defaultCfg)
		if encodeErr != nil {
			return nil, encodeErr
		}
		if saveErr := cs.persist(ctx, data); saveErr != nil {
			return nil, fmt.Errorf("save default config: %w", saveErr)
		}
		cs.mu.Lock()
		cs.value = defaultCfg
		cs.mu.Unlock()
		// Hand out a deep copy: the caller must never alias the live document.
		return cloneConfig(defaultCfg), nil
	}

	var cfg contracts.PlatformConfig
	if err := json.Unmarshal(configJSON, &cfg); err != nil {
		return nil, fmt.Errorf("unmarshal config: %w", err)
	}
	if cfg.MCPServers == nil {
		cfg.MCPServers = make(map[string]contracts.McpServerConfig)
	}
	if cfg.DownstreamAuth == nil {
		cfg.DownstreamAuth = make(map[string]*contracts.DownstreamAuthentication)
	}

	cs.mu.Lock()
	cs.value = &cfg
	cs.mu.Unlock()
	return cloneConfig(&cfg), nil
}

// Get returns a deep copy of the current config.
//
// The copy must be deep: a struct copy would share the MCPServers map with the
// store, so a caller iterating the result would race the next SetServer and
// crash the process with "concurrent map iteration and map write".
func (cs *Store) Get() *contracts.PlatformConfig {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	if cs.value == nil {
		return defaultPlatformConfig()
	}
	return cloneConfig(cs.value)
}

// cloneConfig returns a value that shares no maps, slices or pointers with the
// original.
func cloneConfig(cfg *contracts.PlatformConfig) *contracts.PlatformConfig {
	data, err := json.Marshal(cfg)
	if err != nil {
		// The in-memory value is always marshalable; fall back to a fresh
		// default rather than handing out an alias of the live document.
		return defaultPlatformConfig()
	}
	var clone contracts.PlatformConfig
	if err := json.Unmarshal(data, &clone); err != nil {
		return defaultPlatformConfig()
	}
	return normalizeConfig(&clone)
}

// normalizeConfig guarantees the collections a caller may write through are
// non-nil.
func normalizeConfig(cfg *contracts.PlatformConfig) *contracts.PlatformConfig {
	if cfg.MCPServers == nil {
		cfg.MCPServers = make(map[string]contracts.McpServerConfig)
	}
	if cfg.DownstreamAuth == nil {
		cfg.DownstreamAuth = make(map[string]*contracts.DownstreamAuthentication)
	}
	return cfg
}

// SetServer adds or updates an MCP server configuration.
func (cs *Store) SetServer(ctx context.Context, id string, server contracts.McpServerConfig) error {
	return cs.mutate(ctx, func(next *contracts.PlatformConfig) error {
		next.MCPServers[id] = server
		return nil
	})
}

var ErrServerExists = errors.New("MCP server ID is already registered")

// CreateServer checks the ID under the same lock used by all configuration writers.
func (cs *Store) CreateServer(ctx context.Context, id string, server contracts.McpServerConfig) error {
	return cs.mutate(ctx, func(next *contracts.PlatformConfig) error {
		if _, found := next.MCPServers[id]; found {
			return ErrServerExists
		}
		next.MCPServers[id] = server
		return nil
	})
}

// DeleteServer removes an MCP server and its associated grants.
func (cs *Store) DeleteServer(ctx context.Context, id string) error {
	return cs.DeleteServers(ctx, []string{id})
}

// DeleteServers removes a deployment's endpoint configurations and grants in
// one persisted mutation, so a failed write cannot remove only some endpoints.
func (cs *Store) DeleteServers(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	cs.mu.RLock()
	unloaded := cs.value == nil
	cs.mu.RUnlock()
	if unloaded {
		return nil
	}
	return cs.mutate(ctx, func(next *contracts.PlatformConfig) error {
		removed := make(map[string]struct{}, len(ids))
		for _, id := range ids {
			removed[id] = struct{}{}
			delete(next.MCPServers, id)
			delete(next.DownstreamAuth, id)
		}
		filtered := next.AccessGrants[:0]
		for _, grant := range next.AccessGrants {
			if _, drop := removed[grant.ServerID]; !drop {
				filtered = append(filtered, grant)
			}
		}
		next.AccessGrants = filtered
		return nil
	})
}

// SetAccessGrants replaces the access grant list.
func (cs *Store) SetAccessGrants(ctx context.Context, grants []contracts.AccessGrant) error {
	return cs.mutate(ctx, func(next *contracts.PlatformConfig) error {
		next.AccessGrants = grants
		return nil
	})
}

// SetDownstreamAuth sets authentication for a downstream server.
func (cs *Store) SetDownstreamAuth(ctx context.Context, id string, auth *contracts.DownstreamAuthentication) error {
	return cs.mutate(ctx, func(next *contracts.PlatformConfig) error {
		if auth == nil {
			delete(next.DownstreamAuth, id)
		} else {
			next.DownstreamAuth[id] = auth
		}
		return nil
	})
}

// mutate serializes the complete transaction. Readers retain the last committed
// document while persistence is in progress. A failed write never becomes visible
// or leaks into a later, unrelated successful mutation.
func (cs *Store) mutate(ctx context.Context, apply func(*contracts.PlatformConfig) error) error {
	cs.saveMu.Lock()
	defer cs.saveMu.Unlock()

	next := cs.Get()
	if err := apply(next); err != nil {
		return err
	}
	data, err := cs.encode(next)
	if err != nil {
		return err
	}
	// Decode the exact persisted bytes before publication to detach inserted
	// caller-owned maps, slices, and authentication pointers as well.
	var committed contracts.PlatformConfig
	if err := json.Unmarshal(data, &committed); err != nil {
		return err
	}
	if err := cs.persist(ctx, data); err != nil {
		return err
	}
	cs.mu.Lock()
	cs.value = normalizeConfig(&committed)
	cs.mu.Unlock()
	return nil
}

// encode serialises the document in the backend's own wire form. The file
// backend writes the two-space indentation and trailing newline the TypeScript
// Manager writes, so one file stays readable by both implementations.
func (cs *Store) encode(value *contracts.PlatformConfig) ([]byte, error) {
	if cs.pool != nil {
		return json.Marshal(value)
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func (cs *Store) persist(ctx context.Context, data []byte) error {
	if cs.pool == nil {
		return writeFileAtomic(cs.path, data)
	}
	_, err := cs.pool.Exec(ctx, `
		INSERT INTO mcp_platform.platform_config (id, payload, updated_at)
		VALUES (1, $1, now())
		ON CONFLICT (id) DO UPDATE SET payload = $1, updated_at = now()`, data)
	return err
}

// writeFileAtomic writes a document through a temporary file and a rename, so a
// crash mid-write cannot leave a truncated configuration behind. It is the same
// protocol the TypeScript store uses.
func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temporary := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return nil
}

// readPayload reads the single-row document.
//
// `payload` is the column both implementations agree on. The older Go-only
// `config` column is read as a fallback so a leftover developer database is not
// silently reported as empty; nothing ever writes it again.
func (cs *Store) readPayload(ctx context.Context) ([]byte, error) {
	if cs.pool == nil {
		return os.ReadFile(cs.path)
	}
	var data []byte
	err := cs.pool.QueryRow(ctx,
		"SELECT payload FROM mcp_platform.platform_config WHERE id = 1").Scan(&data)
	if err == nil {
		return data, nil
	}
	var pgError *pgconn.PgError
	if !errors.Is(err, pgx.ErrNoRows) && !(errors.As(err, &pgError) && pgError.Code == "42703") {
		return nil, err
	}
	var legacy []byte
	legacyErr := cs.pool.QueryRow(ctx, "SELECT config FROM mcp_platform.platform_config WHERE id = 1").Scan(&legacy)
	if legacyErr == nil {
		slog.Warn("platform_config.payload is missing; reading the legacy `config` column",
			"hint", "the next write migrates the row to `payload`")
		return legacy, nil
	}
	if !errors.Is(legacyErr, pgx.ErrNoRows) && !(errors.As(legacyErr, &pgError) && pgError.Code == "42703") {
		return nil, legacyErr
	}
	return nil, err
}

func defaultPlatformConfig() *contracts.PlatformConfig {
	return &contracts.PlatformConfig{
		MCPServers:     make(map[string]contracts.McpServerConfig),
		DownstreamAuth: make(map[string]*contracts.DownstreamAuthentication),
		AccessGrants: []contracts.AccessGrant{
			{
				SubjectType: "authenticated",
				SubjectID:   "*",
				ServerID:    "*",
				Actions:     []string{"discover", "call"},
			},
		},
		ClaimMapping: contracts.ClaimMapping{
			Username: "preferred_username",
			Email:    "email",
			TenantID: "tenant_id",
			Groups:   "groups",
			Roles:    "realm_access.roles",
		},
	}
}
