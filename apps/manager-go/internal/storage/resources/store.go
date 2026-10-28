// Package resources persists dynamic MCP resource ownership with expiration.
package resources

import (
	"context"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/contracts"
)

// Store is the Manager-side mirror of the Gateway's dynamic
// resource routing table. It holds no credentials and no MCP state: only
// hashed ownership records with a TTL, so a resources/read that lands on any
// Gateway replica resolves the same URI.
type Store struct {
	pool *pgxpool.Pool
}

// New creates the store.
func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Remember records ownership of each pushed resource key.
func (s *Store) Remember(ctx context.Context, entries []contracts.LearnedResourceEntry) error {
	if len(entries) == 0 {
		return nil
	}
	if len(entries) > contracts.LearnedResourceMaxPush {
		entries = entries[:contracts.LearnedResourceMaxPush]
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, entry := range entries {
		ttl := time.Duration(entry.TTLMS) * time.Millisecond
		if ttl <= 0 || ttl > contracts.LearnedResourceDefaultTTL {
			ttl = contracts.LearnedResourceDefaultTTL
		}
		expiresAt := time.Now().Add(ttl)
		// The key is stored as bytea, matching the Node.js implementation: the
		// wire value is a hex digest and the column holds the raw bytes.
		key, err := decodeResourceKey(entry.Key)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO mcp_platform.learned_resource (resource_key, server_id, expires_at, updated_at)
			VALUES ($1, $2, $3, now())
			ON CONFLICT (resource_key, server_id) DO UPDATE
			SET expires_at = EXCLUDED.expires_at, updated_at = now()`,
			key, entry.ServerID, expiresAt); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// Owners returns the live server ids that own a resource key.
func (s *Store) Owners(ctx context.Context, key string) ([]string, error) {
	decoded, err := decodeResourceKey(key)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT server_id FROM mcp_platform.learned_resource
		WHERE resource_key = $1 AND expires_at > now()
		ORDER BY server_id`, decoded)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// decodeResourceKey turns the wire's hex digest into the bytea the shared table
// stores. Rejecting anything else keeps a malformed key from writing a row that
// no reader can match.
func decodeResourceKey(key string) ([]byte, error) {
	decoded, err := hex.DecodeString(key)
	if err != nil {
		return nil, fmt.Errorf("learned resource key must be hex: %w", err)
	}
	return decoded, nil
}
