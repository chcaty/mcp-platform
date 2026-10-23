package gatewaycontrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/contracts"
)

// PGSnapshotStore persists gateway snapshots in PostgreSQL.
type PGSnapshotStore struct {
	pool  *pgxpool.Pool
	table string
}

// NewPGSnapshotStore creates a PG-backed snapshot store.
func NewPGSnapshotStore(pool *pgxpool.Pool, table string) *PGSnapshotStore {
	if table == "" {
		table = contracts.GatewaySnapshotDefaultTable
	}
	return &PGSnapshotStore{pool: pool, table: table}
}

// Load reads the persisted snapshot from PostgreSQL.
func (s *PGSnapshotStore) Load(ctx context.Context) (*contracts.GatewaySnapshot, error) {
	var revision int64
	var checksum string
	var docJSON []byte

	// The statement comes from the shared contract, so a change to the snapshot
	// row shape cannot land on one implementation only.
	readSQL, err := contracts.GatewaySnapshotReadSQL(s.table)
	if err != nil {
		return nil, err
	}
	err = s.pool.QueryRow(ctx, readSQL).Scan(&revision, &checksum, &docJSON)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("read gateway snapshot: %w", err)
	}

	// Verify the checksum over the stored document bytes rather than the decoded
	// struct: the row may have been written by the TypeScript Manager, whose
	// checksum covers the parsed JSON value, so an explicit null or a field this
	// Go struct does not carry still has to be hashed. The checksum is then
	// rebased onto the typed document, so the snapshot this process serves
	// describes one value and a Gateway can verify it.
	if revision <= 0 {
		return nil, fmt.Errorf("invalid persisted gateway snapshot revision %d", revision)
	}
	if err := contracts.ValidateSnapshotDocument(checksum, docJSON); err != nil {
		return nil, fmt.Errorf("validate persisted gateway snapshot: %w", err)
	}

	var doc contracts.RoutesDocument
	if err := json.Unmarshal(docJSON, &doc); err != nil {
		return nil, fmt.Errorf("decode persisted gateway snapshot: %w", err)
	}

	snap := &contracts.GatewaySnapshot{
		APIVersion:     contracts.GatewayControlAPIVersion,
		Kind:           contracts.GatewaySnapshotKind,
		Revision:       revision,
		Document:       doc,
		ChecksumSHA256: checksum,
	}
	snap.RebaseChecksum()
	return snap, nil
}

// Save persists a snapshot to PostgreSQL.
func (s *PGSnapshotStore) Save(ctx context.Context, snap *contracts.GatewaySnapshot) error {
	docJSON, err := json.Marshal(snap.Document)
	if err != nil {
		return err
	}

	writeSQL, err := contracts.GatewaySnapshotWriteSQL(s.table)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, writeSQL, snap.Revision, snap.ChecksumSHA256, docJSON)
	return err
}
