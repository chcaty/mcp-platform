package contracts

import "fmt"

// --- Task records ----------------------------------------------------------

// TaskRecordStatements is the additive-only DDL for the shared task table.
func TaskRecordStatements(table string) ([]string, error) {
	parsed, err := ParseQualifiedTable("Task-record", table, sharedTableNameMaxLength)
	if err != nil {
		return nil, err
	}
	return []string{
		fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s", parsed.Schema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
  task_id          text        NOT NULL,
  source_server_id text        NOT NULL,
  pod_id           text,
  owner_hash       bytea       NOT NULL,
  status           text        NOT NULL DEFAULT 'working',
  result           jsonb,
  error            text,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now(),
  expires_at       timestamptz NOT NULL,
  PRIMARY KEY (task_id, source_server_id)
)`, parsed.Qualified),
		// HPA signal: active tasks per replica. Partial, because a terminal row
		// is never part of the aggregate.
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s_pod_idx ON %s (pod_id) WHERE status = 'working'", parsed.Name, parsed.Qualified),
		// Listing one caller's in-flight tasks, and the owner check that keeps
		// one user's task ids from being probed by another.
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s_owner_idx ON %s (owner_hash, source_server_id) WHERE status = 'working'", parsed.Name, parsed.Qualified),
		// TTL sweep.
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s_expiry_idx ON %s (expires_at)", parsed.Name, parsed.Qualified),
	}, nil
}

// TaskRecordGrantSQL grants a Gateway role read/write access to the task table.
func TaskRecordGrantSQL(table, role string) ([]string, error) {
	return tableGrantSQL("Task-record", table, role, sharedTableNameMaxLength)
}

// --- Learned resources -----------------------------------------------------

// LearnedResourceStatements is the additive-only DDL for the shared routing table.
func LearnedResourceStatements(table string) ([]string, error) {
	parsed, err := ParseQualifiedTable("Learned-resource", table, sharedTableNameMaxLength)
	if err != nil {
		return nil, err
	}
	statements := []string{
		fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s", parsed.Schema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
  resource_key bytea       NOT NULL,
  server_id    text        NOT NULL,
  expires_at   timestamptz NOT NULL,
  updated_at   timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (resource_key, server_id)
)`, parsed.Qualified),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s_expiry_idx ON %s (expires_at)", parsed.Name, parsed.Qualified),
	}
	target, _ := LearnedResourceTargetTable(table)
	return append(statements,
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
  resource_key bytea       NOT NULL,
  server_id    text        NOT NULL,
  pod_id       text        NOT NULL DEFAULT '',
  target_id    text        NOT NULL,
  expires_at   timestamptz NOT NULL,
  updated_at   timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (resource_key, server_id, pod_id, target_id)
)`, target),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s_target_expiry_idx ON %s (expires_at)", parsed.Name, target),
	), nil
}

// LearnedResourceTargetTable holds runtime-specific owners separately so an
// existing server-only table needs no destructive primary-key migration.
func LearnedResourceTargetTable(table string) (string, error) {
	parsed, err := ParseQualifiedTable("Learned-resource", table, sharedTableNameMaxLength)
	if err != nil {
		return "", err
	}
	return parsed.Schema + "." + parsed.Name + "_target", nil
}

// LearnedResourceGrantSQL grants a Gateway role read/write access to the table.
func LearnedResourceGrantSQL(table, role string) ([]string, error) {
	statements, err := tableGrantSQL("Learned-resource", table, role, sharedTableNameMaxLength)
	if err != nil {
		return nil, err
	}
	target, _ := LearnedResourceTargetTable(table)
	return append(statements, fmt.Sprintf("GRANT SELECT, INSERT, UPDATE, DELETE ON %s TO %s", target, role)), nil
}

func tableGrantSQL(kind, table, role string, maxNameLength int) ([]string, error) {
	parsed, err := ParseQualifiedTable(kind, table, maxNameLength)
	if err != nil {
		return nil, err
	}
	if !plainIdentifierPattern.MatchString(role) {
		return nil, fmt.Errorf("invalid role name %q", role)
	}
	return []string{
		fmt.Sprintf("GRANT USAGE ON SCHEMA %s TO %s", parsed.Schema, role),
		fmt.Sprintf("GRANT SELECT, INSERT, UPDATE, DELETE ON %s TO %s", parsed.Qualified, role),
	}, nil
}

// --- Gateway snapshot ------------------------------------------------------

// GatewaySnapshotStatements is the DDL for the single-row control snapshot.
func GatewaySnapshotStatements(table string) ([]string, error) {
	parsed, err := ParseQualifiedTable("Gateway snapshot", table, sharedTableNameMaxLength)
	if err != nil {
		return nil, err
	}
	return []string{
		fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s", parsed.Schema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
  id         integer     PRIMARY KEY CHECK (id = 1),
  revision   bigint      NOT NULL,
  checksum   text        NOT NULL,
  document   jsonb       NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now()
)`, parsed.Qualified),
	}, nil
}

// GatewaySnapshotReadSQL reads the persisted snapshot.
func GatewaySnapshotReadSQL(table string) (string, error) {
	parsed, err := ParseQualifiedTable("Gateway snapshot", table, sharedTableNameMaxLength)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("SELECT revision, checksum, document FROM %s WHERE id = 1", parsed.Qualified), nil
}

// GatewaySnapshotWriteSQL upserts the persisted snapshot.
func GatewaySnapshotWriteSQL(table string) (string, error) {
	parsed, err := ParseQualifiedTable("Gateway snapshot", table, sharedTableNameMaxLength)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`INSERT INTO %s (id, revision, checksum, document, updated_at)
VALUES (1, $1, $2, $3, now())
ON CONFLICT (id) DO UPDATE SET revision = $1, checksum = $2, document = $3, updated_at = now()`, parsed.Qualified), nil
}
