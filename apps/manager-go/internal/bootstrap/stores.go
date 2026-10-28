package bootstrap

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/contracts"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

// StoreBackend selects the persistence backend of the control-plane state
// documents.
//
// It mirrors the TypeScript `DATA_BACKEND` choice, except that the switch is the
// presence of a pool rather than the variable: the composition root opens
// PostgreSQL whenever DATABASE_URL is set, so a reachable pool means the entity
// tables are authoritative and the JSON documents are only a legacy seed.
type StoreBackend struct {
	// Pool is the open PostgreSQL pool; nil selects the file backend.
	Pool *pgxpool.Pool
	// DataDir is the directory the file backend writes its JSON documents to.
	DataDir string
	// SeedFromJSON imports a legacy JSON document once, when the PostgreSQL
	// tables are still empty (MIGRATE_JSON_TO_PG=true).
	SeedFromJSON bool
}

// NewStoreBackend builds the backend descriptor from the resolved configuration.
func NewStoreBackend(pool *pgxpool.Pool, config *Config) StoreBackend {
	backend := StoreBackend{Pool: pool}
	if config != nil {
		backend.DataDir = config.DataDir
		backend.SeedFromJSON = config.MigrateJSONToPG
	}
	return backend
}

// Pool returns the PostgreSQL pool of an initialised state, or nil when no
// database is configured.
func (s *State) Pool() *pgxpool.Pool {
	if s == nil || s.Database == nil {
		return nil
	}
	return s.Database.Pool
}

// Store returns the state store for one document type: a PostgreSQL entity
// store when a pool is configured, the JSON-file store otherwise.
//
// fileName is the document's name under DataDir and the file the one-time
// migration reads; it is the same name the TypeScript Manager used, so an
// existing data directory is picked up unchanged.
func Store[T any](
	backend StoreBackend,
	fileName string,
	tables []docstore.Table,
	create func() T,
	normalize func(T) T,
) statestore.Store[T] {
	if backend.Pool == nil {
		return docstore.NewFile[T](filepath.Join(backend.DataDir, fileName), create, normalize)
	}
	seed := ""
	if backend.SeedFromJSON {
		seed = filepath.Join(backend.DataDir, fileName)
	}
	return docstore.NewPostgres[T](backend.Pool, tables, seed, create, normalize)
}

// DocumentPath returns the JSON file one document type is stored in, so the
// composition root can log the backend it selected.
func DocumentPath(backend StoreBackend, fileName string) string {
	return filepath.Join(backend.DataDir, fileName)
}

// FileSnapshotStore persists the gateway route snapshot as a single JSON
// document, mirroring GatewayControlServer's snapshotPath
// (GATEWAY_SNAPSHOT_PATH). It implements the same Load/Save contract as
// gatewaycontrol.PGSnapshotStore, so the Manager keeps its route revision across a
// restart on the file backend too.
type FileSnapshotStore struct {
	mu   sync.Mutex
	path string
}

// NewFileSnapshotStore creates a snapshot store over one JSON file. An empty
// path keeps the snapshot in memory only.
func NewFileSnapshotStore(path string) *FileSnapshotStore {
	return &FileSnapshotStore{path: path}
}

// Load reads the persisted snapshot. A missing file is not an error: it means
// no snapshot has been published yet.
func (s *FileSnapshotStore) Load(ctx context.Context) (*contracts.GatewaySnapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read gateway snapshot %s: %w", s.path, err)
	}
	var snapshot contracts.GatewaySnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, fmt.Errorf("decode gateway snapshot %s: %w", s.path, err)
	}
	return &snapshot, nil
}

// Save writes the snapshot atomically (temp file plus rename), so a crash can
// never leave a half-written document behind.
func (s *FileSnapshotStore) Save(ctx context.Context, snapshot *contracts.GatewaySnapshot) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.path == "" || snapshot == nil {
		return nil
	}
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return fmt.Errorf("encode gateway snapshot: %w", err)
	}
	data = append(data, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("create gateway snapshot directory: %w", err)
	}
	temporary := fmt.Sprintf("%s.%d.tmp", s.path, os.Getpid())
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return fmt.Errorf("write gateway snapshot: %w", err)
	}
	if err := os.Rename(temporary, s.path); err != nil {
		return fmt.Errorf("replace gateway snapshot: %w", err)
	}
	return nil
}
