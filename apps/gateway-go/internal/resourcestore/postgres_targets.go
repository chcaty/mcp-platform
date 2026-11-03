package resourcestore

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/mcp-platform/contracts"
)

func (s *Postgres) Remember(ctx context.Context, entries []contracts.LearnedResourceEntry) error {
	legacy, runtime := []contracts.LearnedResourceEntry{}, []contracts.LearnedResourceEntry{}
	for _, entry := range entries {
		if _, err := hex.DecodeString(entry.Key); err != nil {
			return fmt.Errorf("learned resource key must be hex: %w", err)
		}
		if !contracts.IsLearnedResourceOwner(entry.Owner()) {
			return fmt.Errorf("invalid learned-resource owner")
		}
		if entry.TargetID == "" {
			legacy = append(legacy, entry)
		} else {
			runtime = append(runtime, entry)
		}
	}
	if err := s.rememberLegacy(ctx, legacy); err != nil {
		return err
	}
	if len(runtime) == 0 {
		return nil
	}
	if err := s.ensureReady(ctx); err != nil {
		return err
	}
	table, _ := contracts.LearnedResourceTargetTable(s.table)
	pending := map[string]contracts.LearnedResourceEntry{}
	order := []string{}
	for _, entry := range runtime {
		id := entry.Key + "\x00" + entry.ServerID + "\x00" + entry.PodID + "\x00" + entry.TargetID
		previous, exists := pending[id]
		if !exists {
			order = append(order, id)
		}
		if !exists || learnedResourceTTL(previous.TTLMS) < learnedResourceTTL(entry.TTLMS) {
			pending[id] = entry
		}
	}
	chunkSize := s.insertChunkSize
	if chunkSize <= 0 {
		chunkSize = contracts.LearnedResourceMaxPush
	}
	now := s.clock()
	for start := 0; start < len(order); start += chunkSize {
		end := min(start+chunkSize, len(order))
		var sql strings.Builder
		fmt.Fprintf(&sql, "WITH written AS (INSERT INTO %s (resource_key, server_id, pod_id, target_id, expires_at) VALUES ", table)
		args := make([]any, 0, (end-start)*5)
		for index, id := range order[start:end] {
			if index > 0 {
				sql.WriteByte(',')
			}
			base := index*5 + 1
			fmt.Fprintf(&sql, "($%d,$%d,$%d,$%d,$%d)", base, base+1, base+2, base+3, base+4)
			entry := pending[id]
			key, _ := hex.DecodeString(entry.Key)
			args = append(args, key, entry.ServerID, entry.PodID, entry.TargetID, now.Add(learnedResourceTTL(entry.TTLMS)))
		}
		sql.WriteString(" ON CONFLICT (resource_key, server_id, pod_id, target_id) DO UPDATE SET expires_at = GREATEST(" + table + ".expires_at, EXCLUDED.expires_at), updated_at = now() RETURNING resource_key, server_id) DELETE FROM " + s.table + " legacy USING written WHERE legacy.resource_key = written.resource_key AND legacy.server_id = written.server_id")
		if _, err := s.pool.Exec(ctx, sql.String(), args...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Postgres) Targets(ctx context.Context, key string) ([]contracts.LearnedResourceOwner, error) {
	if err := s.ensureReady(ctx); err != nil {
		return nil, err
	}
	decoded, err := hex.DecodeString(key)
	if err != nil {
		return nil, fmt.Errorf("learned resource key must be hex: %w", err)
	}
	table, _ := contracts.LearnedResourceTargetTable(s.table)
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
SELECT server_id, '' AS pod_id, '' AS target_id FROM %s WHERE resource_key = $1 AND expires_at > now()
UNION ALL
SELECT server_id, pod_id, target_id FROM %s WHERE resource_key = $1 AND expires_at > now()
ORDER BY server_id, pod_id, target_id LIMIT %d`, s.table, table, contracts.LearnedResourceMaxEntries+1), decoded)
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
