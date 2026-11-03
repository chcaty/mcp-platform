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
	for _, entry := range entries {
		if !contracts.IsLearnedResourceOwner(entry.Owner()) {
			return fmt.Errorf("invalid learned-resource owner")
		}
		if _, err := decodeResourceKey(entry.Key); err != nil {
			return err
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, entry := range entries {
		ttl := contracts.LearnedResourceDefaultTTL
		if entry.TTLMS > 0 && entry.TTLMS <= ttl.Milliseconds() {
			ttl = time.Duration(entry.TTLMS) * time.Millisecond
		}
		expiresAt := time.Now().Add(ttl)
		// The key is stored as bytea, matching the Node.js implementation: the
		// wire value is a hex digest and the column holds the raw bytes.
		key, err := decodeResourceKey(entry.Key)
		if err != nil {
			return err
		}
		if entry.TargetID != "" {
			if _, err := tx.Exec(ctx, `
				WITH written AS (INSERT INTO mcp_platform.learned_resource_target (resource_key, server_id, pod_id, target_id, expires_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, now())
				ON CONFLICT (resource_key, server_id, pod_id, target_id) DO UPDATE
				SET expires_at = GREATEST(mcp_platform.learned_resource_target.expires_at, EXCLUDED.expires_at), updated_at = now()
				RETURNING resource_key, server_id)
				DELETE FROM mcp_platform.learned_resource legacy USING written
				WHERE legacy.resource_key = written.resource_key AND legacy.server_id = written.server_id`,
				key, entry.ServerID, entry.PodID, entry.TargetID, expiresAt); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO mcp_platform.learned_resource (resource_key, server_id, expires_at, updated_at)
			SELECT $1, $2, $3, now() WHERE NOT EXISTS (
				SELECT 1 FROM mcp_platform.learned_resource_target WHERE resource_key=$1 AND server_id=$2 AND expires_at > now())
			ON CONFLICT (resource_key, server_id) DO UPDATE
			SET expires_at = EXCLUDED.expires_at, updated_at = now()`,
			key, entry.ServerID, expiresAt); err != nil {
			return err
		}
	}
	statements, err := contracts.LearnedResourceRetentionSQL(contracts.LearnedResourceDefaultTable)
	if err != nil {
		return err
	}
	for _, statement := range statements {
		if _, err := tx.Exec(ctx, statement); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// Owners returns the live server ids that own a resource key.
func (s *Store) Owners(ctx context.Context, key string) ([]string, error) {
	owners, err := s.Targets(ctx, key)
	return contracts.LearnedResourceServerIDs(owners), err
}

func (s *Store) Targets(ctx context.Context, key string) ([]contracts.LearnedResourceOwner, error) {
	decoded, err := decodeResourceKey(key)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT server_id, '' AS pod_id, '' AS target_id FROM mcp_platform.learned_resource
		WHERE resource_key = $1 AND expires_at > now()
		UNION ALL
		SELECT server_id, pod_id, target_id FROM mcp_platform.learned_resource_target
		WHERE resource_key = $1 AND expires_at > now()
		ORDER BY server_id, pod_id, target_id LIMIT 5001`, decoded)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	owners := []contracts.LearnedResourceOwner{}
	for rows.Next() {
		var owner contracts.LearnedResourceOwner
		if err := rows.Scan(&owner.ServerID, &owner.PodID, &owner.TargetID); err != nil {
			return nil, err
		}
		owners = append(owners, owner)
	}
	if len(owners) > contracts.LearnedResourceMaxEntries {
		return nil, fmt.Errorf("too many runtime owners for resource")
	}
	return contracts.MergeLearnedResourceOwners(owners), rows.Err()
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
