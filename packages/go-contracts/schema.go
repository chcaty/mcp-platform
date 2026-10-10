package contracts

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// PostgreSQL schema DDL shared by the Manager and the Gateway.
//
// The Manager is the platform's single migration owner; it executes these
// statements on startup. A Gateway replica only probes for the table with
// to_regclass and falls back to the same statements when it is genuinely
// missing, which is what lets a Gateway run under a role with no DDL privilege.
//
// Every statement here mirrors the removed packages/contracts/src/*.ts statement for
// statement, and schema_contract_test.go proves it by comparing the generated
// SQL against a fixture exported from the TypeScript implementation
// (scripts/export-schema-ddl.ts). Change one side, regenerate the fixture, and
// the test tells you whether the other side agrees.

const (
	// AuditEventDefaultTable is the monthly-retention, daily-partitioned audit log.
	AuditEventDefaultTable = "mcp_platform.audit_event"
	// GatewaySnapshotDefaultTable holds the single-row Manager control snapshot.
	GatewaySnapshotDefaultTable = "mcp_platform.gateway_snapshot"
	// LearnedResourceDefaultTable maps a hashed resource key to its owning server.
	LearnedResourceDefaultTable = "mcp_platform.learned_resource"

	// AuditRetentionDefaultDays is how much audit history is kept, in days.
	AuditRetentionDefaultDays = 90
	// AuditPartitionLookaheadDays is how many future days are materialised.
	AuditPartitionLookaheadDays = 7
	// AuditPartitionLookbehindDays is how many past days are materialised.
	AuditPartitionLookbehindDays = 1

	// auditTableNameMaxLength keeps generated index and partition names within
	// PostgreSQL's 63-byte identifier limit.
	auditTableNameMaxLength = 40
	// sharedTableNameMaxLength is the same bound for the other shared tables.
	sharedTableNameMaxLength = 40
)

var (
	qualifiedIdentifierPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)
	plainIdentifierPattern     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	auditDayPattern            = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// QualifiedTable is a validated, optionally schema-qualified table name.
type QualifiedTable struct {
	Schema string
	Name   string
	// Qualified is the original, validated name.
	Qualified string
}

// ParseQualifiedTable validates a table name before it is interpolated into
// SQL. It mirrors the assert*Table helpers in the TypeScript contracts.
func ParseQualifiedTable(kind, table string, maxNameLength int) (QualifiedTable, error) {
	if !qualifiedIdentifierPattern.MatchString(table) {
		return QualifiedTable{}, fmt.Errorf("%s table must be a qualified SQL identifier, received %q", kind, table)
	}
	schema, name := "public", table
	if index := strings.Index(table, "."); index >= 0 {
		schema, name = table[:index], table[index+1:]
	}
	if maxNameLength > 0 && len(name) > maxNameLength {
		return QualifiedTable{}, fmt.Errorf(
			"%s table name must be at most %d characters so its index names fit in 63, received %q",
			kind, maxNameLength, name)
	}
	return QualifiedTable{Schema: schema, Name: name, Qualified: table}, nil
}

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
	return []string{
		fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s", parsed.Schema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
  resource_key bytea       NOT NULL,
  server_id    text        NOT NULL,
  expires_at   timestamptz NOT NULL,
  updated_at   timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (resource_key, server_id)
)`, parsed.Qualified),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s_expiry_idx ON %s (expires_at)", parsed.Name, parsed.Qualified),
	}, nil
}

// LearnedResourceGrantSQL grants a Gateway role read/write access to the table.
func LearnedResourceGrantSQL(table, role string) ([]string, error) {
	return tableGrantSQL("Learned-resource", table, role, sharedTableNameMaxLength)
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

// --- Audit log -------------------------------------------------------------

// AuditEventStatements is the DDL for the partitioned audit parent table and
// its indexes. Indexes declared on the parent are partitioned indexes, so
// PostgreSQL attaches a matching index to every partition created later.
func AuditEventStatements(table string) ([]string, error) {
	parsed, err := ParseQualifiedTable("Audit", table, auditTableNameMaxLength)
	if err != nil {
		return nil, err
	}
	return []string{
		fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s", parsed.Schema),
		// The primary key has to contain the partition key, so it is (timestamp, id).
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
  "timestamp"     timestamptz NOT NULL,
  id              uuid        NOT NULL DEFAULT gen_random_uuid(),
  source          text        NOT NULL,
  request_id      text        NOT NULL,
  subject         text        NOT NULL,
  username        text,
  action          text        NOT NULL,
  server_id       text,
  target          text,
  allowed         boolean     NOT NULL,
  duration_ms     integer,
  error           text,
  request         jsonb,
  authentication  jsonb,
  payload         jsonb       NOT NULL,
  PRIMARY KEY ("timestamp", id)
) PARTITION BY RANGE ("timestamp")`, parsed.Qualified),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS %s_timestamp_idx ON %s ("timestamp" DESC)`, parsed.Name, parsed.Qualified),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s_subject_idx ON %s (subject, \"timestamp\" DESC)", parsed.Name, parsed.Qualified),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s_action_idx ON %s (action, \"timestamp\" DESC)", parsed.Name, parsed.Qualified),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s_server_idx ON %s (server_id, \"timestamp\" DESC)", parsed.Name, parsed.Qualified),
	}, nil
}

// AuditEventInsertColumns are the columns written per event; `id` is generated
// by the database default.
var AuditEventInsertColumns = []string{
	`"timestamp"`, "source", "request_id", "subject", "username", "action",
	"server_id", "target", "allowed", "duration_ms", "error", "request", "authentication", "payload",
}

// AuditEventInsertSQL is the shared append statement.
func AuditEventInsertSQL(table string) (string, error) {
	parsed, err := ParseQualifiedTable("Audit", table, auditTableNameMaxLength)
	if err != nil {
		return "", err
	}
	placeholders := make([]string, len(AuditEventInsertColumns))
	for index := range AuditEventInsertColumns {
		placeholders[index] = fmt.Sprintf("$%d", index+1)
	}
	return fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)",
		parsed.Qualified, strings.Join(AuditEventInsertColumns, ", "), strings.Join(placeholders, ", ")), nil
}

// AuditRecentSQL is the newest-first read used by `GET /api/audit`; the JSONB
// payload preserves the whole event.
func AuditRecentSQL(table string) (string, error) {
	parsed, err := ParseQualifiedTable("Audit", table, auditTableNameMaxLength)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`SELECT payload FROM %s ORDER BY "timestamp" DESC, id DESC LIMIT $1`, parsed.Qualified), nil
}

// AuditGrantSQL grants a Gateway role append-only access to the audit log.
//
// INSERT on the partitioned parent is enough: PostgreSQL checks the target
// relation and not each partition, so daily partitions created later need no
// extra grant.
func AuditGrantSQL(table, role string) ([]string, error) {
	parsed, err := ParseQualifiedTable("Audit", table, auditTableNameMaxLength)
	if err != nil {
		return nil, err
	}
	if !plainIdentifierPattern.MatchString(role) {
		return nil, fmt.Errorf("invalid role name %q", role)
	}
	return []string{
		fmt.Sprintf("GRANT USAGE ON SCHEMA %s TO %s", parsed.Schema, role),
		fmt.Sprintf("GRANT INSERT ON %s TO %s", parsed.Qualified, role),
	}, nil
}

// AuditPartitionListSQL lists the parent table's existing partition relations.
func AuditPartitionListSQL(table string) (string, error) {
	parsed, err := ParseQualifiedTable("Audit", table, auditTableNameMaxLength)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`SELECT c.relname AS name FROM pg_class c
JOIN pg_inherits i ON i.inhrelid = c.oid
WHERE i.inhparent = to_regclass('%s') AND c.relispartition`, parsed.Qualified), nil
}

// AuditMaintenanceOptions configures one partition maintenance pass.
//
// The three numeric knobs are pointers so that "left unset" (use the platform
// default) stays distinct from an explicit zero — the TypeScript planner makes
// that distinction with `??`, and collapsing it would silently turn
// `lookaheadDays: 0` back into a seven-day window.
type AuditMaintenanceOptions struct {
	// Table is the audit parent table. Defaults to AuditEventDefaultTable.
	Table string
	// Now is the reference instant; defaults to time.Now().UTC().
	Now time.Time
	// ExistingPartitions are the parent's current partition relation names.
	ExistingPartitions []string
	// RetentionDays is how much history to keep; 0 keeps every partition.
	// Unset uses AuditRetentionDefaultDays.
	RetentionDays *int
	// LookaheadDays and LookbehindDays bound the materialised window; unset
	// uses AuditPartitionLookaheadDays / AuditPartitionLookbehindDays.
	LookaheadDays  *int
	LookbehindDays *int
}

// IntPtr returns a pointer to value, for the optional audit knobs.
func IntPtr(value int) *int { return &value }

func intOrDefault(value *int, fallback int) int {
	if value == nil {
		return fallback
	}
	if *value < 0 {
		return 0
	}
	return *value
}

// AuditMaintenanceStatements plans one maintenance pass: attach the rolling
// forward window and drop whole day partitions older than the retention cutoff.
//
// Dropping by name (rather than parsing partition bounds) is deterministic
// because the Manager owns the naming convention. It mirrors auditMaintenancePlan
// in the TypeScript contracts.
func AuditMaintenanceStatements(options AuditMaintenanceOptions) ([]string, error) {
	table := options.Table
	if table == "" {
		table = AuditEventDefaultTable
	}
	parsed, err := ParseQualifiedTable("Audit", table, auditTableNameMaxLength)
	if err != nil {
		return nil, err
	}

	now := options.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	lookahead := intOrDefault(options.LookaheadDays, AuditPartitionLookaheadDays)
	lookbehind := intOrDefault(options.LookbehindDays, AuditPartitionLookbehindDays)
	retention := intOrDefault(options.RetentionDays, AuditRetentionDefaultDays)

	today := now.UTC().Format("2006-01-02")
	existing := make(map[string]bool, len(options.ExistingPartitions))
	for _, partition := range options.ExistingPartitions {
		existing[partition] = true
	}

	statements := make([]string, 0, lookahead+lookbehind+1)
	for offset := -lookbehind; offset <= lookahead; offset++ {
		day, err := ShiftAuditDay(today, offset)
		if err != nil {
			return nil, err
		}
		name, err := AuditPartitionName(table, day)
		if err != nil {
			return nil, err
		}
		if existing[name] {
			continue
		}
		statement, err := CreateAuditPartitionStatement(table, day)
		if err != nil {
			return nil, err
		}
		statements = append(statements, statement)
	}

	if retention > 0 {
		cutoff, err := ShiftAuditDay(today, -retention)
		if err != nil {
			return nil, err
		}
		type expired struct {
			partition string
			day       string
		}
		var drops []expired
		for _, partition := range options.ExistingPartitions {
			day, ok := ParseAuditPartitionDay(table, partition)
			if !ok || day >= cutoff {
				continue
			}
			drops = append(drops, expired{partition: partition, day: day})
		}
		sort.Slice(drops, func(i, j int) bool { return drops[i].day < drops[j].day })
		for _, entry := range drops {
			statements = append(statements, fmt.Sprintf("DROP TABLE IF EXISTS %s.%s", parsed.Schema, entry.partition))
		}
	}

	return statements, nil
}

// AuditPartitionDay is the UTC day bucket an instant belongs to, in the
// YYYY-MM-DD form the partition names are built from.
func AuditPartitionDay(instant time.Time) string {
	return instant.UTC().Format("2006-01-02")
}

// AuditPartitionName is the unqualified daily partition name, e.g.
// `audit_event_p_20250131`.
func AuditPartitionName(table, day string) (string, error) {
	parsed, err := ParseQualifiedTable("Audit", table, auditTableNameMaxLength)
	if err != nil {
		return "", err
	}
	if !auditDayPattern.MatchString(day) {
		return "", fmt.Errorf("invalid audit partition day %q", day)
	}
	return parsed.Name + "_p_" + strings.ReplaceAll(day, "-", ""), nil
}

// CreateAuditPartitionStatement attaches one UTC day to the parent table.
func CreateAuditPartitionStatement(table, day string) (string, error) {
	parsed, err := ParseQualifiedTable("Audit", table, auditTableNameMaxLength)
	if err != nil {
		return "", err
	}
	name, err := AuditPartitionName(table, day)
	if err != nil {
		return "", err
	}
	next, err := ShiftAuditDay(day, 1)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS %s.%s\nPARTITION OF %s FOR VALUES FROM ('%s 00:00:00+00') TO ('%s 00:00:00+00')",
		parsed.Schema, name, parsed.Qualified, day, next), nil
}

// ParseAuditPartitionDay recovers the day a partition covers from its relation
// name, if the name is one of ours.
func ParseAuditPartitionDay(table, partition string) (string, bool) {
	parsed, err := ParseQualifiedTable("Audit", table, auditTableNameMaxLength)
	if err != nil {
		return "", false
	}
	prefix := parsed.Name + "_p_"
	if !strings.HasPrefix(partition, prefix) {
		return "", false
	}
	raw := strings.TrimPrefix(partition, prefix)
	if len(raw) != 8 {
		return "", false
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	day := raw[0:4] + "-" + raw[4:6] + "-" + raw[6:8]
	if _, err := time.Parse("2006-01-02", day); err != nil {
		return "", false
	}
	return day, true
}

// ShiftAuditDay shifts a YYYY-MM-DD day string by whole days (UTC).
func ShiftAuditDay(day string, offsetDays int) (string, error) {
	parsed, err := time.Parse("2006-01-02", day)
	if err != nil {
		return "", fmt.Errorf("invalid audit day %q", day)
	}
	return parsed.AddDate(0, 0, offsetDays).Format("2006-01-02"), nil
}

// SharedSchemaStatements returns every statement the shared tables need, in a
// stable order. The Manager executes them; the Gateway falls back to them only
// when a table is missing.
func SharedSchemaStatements() ([]string, error) {
	var statements []string
	groups := []func() ([]string, error){
		func() ([]string, error) { return LearnedResourceStatements(LearnedResourceDefaultTable) },
		func() ([]string, error) { return TaskRecordStatements(TaskRecordDefaultTable) },
		func() ([]string, error) { return GatewaySnapshotStatements(GatewaySnapshotDefaultTable) },
		func() ([]string, error) { return AuditEventStatements(AuditEventDefaultTable) },
	}
	for _, group := range groups {
		generated, err := group()
		if err != nil {
			return nil, err
		}
		statements = append(statements, generated...)
	}
	return statements, nil
}
