package contracts

import "fmt"

// LearnedResourceRetentionSQL bounds both legacy and runtime rows together.
// Expiry and capacity eviction use small locked batches so Gateway replicas can
// share cleanup without blocking each other's resource writes.
func LearnedResourceRetentionSQL(table string) ([]string, error) {
	if _, err := ParseQualifiedTable("Learned-resource", table, sharedTableNameMaxLength); err != nil {
		return nil, err
	}
	target, _ := LearnedResourceTargetTable(table)
	statements := make([]string, 0, 2)
	for source, current := range []string{table, target} {
		statements = append(statements, fmt.Sprintf(`WITH overflow AS (
  SELECT source, row_id FROM (
    SELECT 0 AS source, ctid AS row_id, updated_at FROM %s WHERE expires_at > now()
    UNION ALL
    SELECT 1 AS source, ctid AS row_id, updated_at FROM %s WHERE expires_at > now()
  ) owners ORDER BY updated_at DESC, source, row_id OFFSET %d
)
DELETE FROM %s WHERE ctid IN (
  SELECT ctid FROM %s
  WHERE expires_at <= now() OR ctid IN (SELECT row_id FROM overflow WHERE source = %d)
  ORDER BY expires_at, updated_at LIMIT 500 FOR UPDATE SKIP LOCKED
)`, table, target, LearnedResourceMaxEntries, current, current, source))
	}
	return statements, nil
}
