package postgres

import (
	"fmt"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/configvalue"
)

// The platform's PostgreSQL schema, as the Manager creates it.
//
// The Manager is the platform's single migration owner: it executes every
// statement here on startup, which is what lets a Gateway replica run under a
// role with no DDL privilege. The statements mirror the Node.js implementation
// (`the removed apps/manager/src/database.ts` plus the shared builders in
// `the removed packages/contracts/src/*.ts`) and are compared against a fixture exported
// from it by scripts/export-schema-ddl.ts — see schema_contract_test.go.
//
// Entity tables all share the shape (id, payload jsonb, updated_at): the
// document is the source of truth and the hot fields are indexed with JSONB
// expression indexes rather than duplicated into columns that would drift.

// EntityTable is one document-backed state table.
type EntityTable struct {
	Table string
	// Indexes are complete CREATE INDEX statements. The index name must be
	// unqualified: PostgreSQL creates it in the table's schema and rejects a
	// schema-qualified index name.
	Indexes []string
}

// entityTables are the document-backed state tables, in creation order.
//
// local_runtime_config is the one addition over the Node.js schema (which keeps
// that document in a JSON file); the contract test records it as an explicit
// allowlisted extra so a future accidental divergence still fails.
var entityTables = []EntityTable{
	{Table: "mcp_platform.authorization_codes"},
	{Table: "mcp_platform.release_versions"},
	{Table: "mcp_platform.catalog_repositories"},
	{Table: "mcp_platform.catalog_checkouts", Indexes: []string{
		"CREATE INDEX IF NOT EXISTS catalog_checkouts_repo_idx ON mcp_platform.catalog_checkouts ((payload->>'repoId'))",
	}},
	{Table: "mcp_platform.service_catalog", Indexes: []string{
		"CREATE INDEX IF NOT EXISTS service_catalog_observed_idx ON mcp_platform.service_catalog ((payload->>'observedState'))",
		"CREATE INDEX IF NOT EXISTS service_catalog_desired_idx ON mcp_platform.service_catalog ((payload->>'desiredState'))",
	}},
	{Table: "mcp_platform.builds", Indexes: []string{
		"CREATE INDEX IF NOT EXISTS builds_phase_idx ON mcp_platform.builds ((payload->>'phase'))",
		"CREATE INDEX IF NOT EXISTS builds_repo_idx ON mcp_platform.builds ((payload->>'repoId'))",
		"CREATE INDEX IF NOT EXISTS builds_updated_idx ON mcp_platform.builds (updated_at DESC)",
	}},
	{Table: "mcp_platform.deployments", Indexes: []string{
		"CREATE INDEX IF NOT EXISTS deployments_state_idx ON mcp_platform.deployments ((payload->>'state'))",
		"CREATE INDEX IF NOT EXISTS deployments_repo_idx ON mcp_platform.deployments ((payload->>'repoId'))",
		"CREATE INDEX IF NOT EXISTS deployments_updated_idx ON mcp_platform.deployments (updated_at DESC)",
	}},
	{Table: "mcp_platform.pipelines", Indexes: []string{
		"CREATE INDEX IF NOT EXISTS pipelines_phase_idx ON mcp_platform.pipelines ((payload->>'phase'))",
	}},
	{Table: "mcp_platform.tool_publications"},
	{Table: "mcp_platform.local_runtime_config"},
}

// EntityTables exposes the document-backed state tables (name plus index DDL)
// for tooling such as `manager db-check`.
func EntityTables() []EntityTable {
	tables := make([]EntityTable, len(entityTables))
	copy(tables, entityTables)
	return tables
}

// entityTableDDL is the shared shape of every document-backed state table.
func entityTableDDL(table string) string {
	return fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
  id         text        PRIMARY KEY,
  payload    jsonb       NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now()
)`, table)
}

// PlatformSchemaOptions configures one platform DDL pass.
type PlatformSchemaOptions struct {
	// Now is the reference instant for the rolling audit window.
	Now time.Time
	// ExistingAuditPartitions are the audit parent's current partitions.
	ExistingAuditPartitions []string
	// AuditRetentionDays overrides contracts.AuditRetentionDefaultDays; a
	// pointer so an explicit 0 (keep everything) is distinguishable.
	AuditRetentionDays *int
	// Table name overrides; empty means the contract default.
	AuditTable           string
	TaskRecordTable      string
	LearnedResourceTable string
	GatewaySnapshotTable string

	// StrictArchiveTables, when true, makes the caller's DDL pass fail rather
	// than skip when the audit parent already holds partitions from another
	// naming scheme (a mixed daily/monthly database).
	StrictArchiveTables bool
}

// PlatformStatements returns every statement needed to bring the platform
// schema up to date. It is additive and idempotent: safe to run on every start.
func PlatformStatements(options PlatformSchemaOptions) ([]string, error) {
	statements := []string{"CREATE SCHEMA IF NOT EXISTS mcp_platform"}

	for _, table := range entityTables {
		statements = append(statements, entityTableDDL(table.Table))
	}
	for _, table := range entityTables {
		statements = append(statements, table.Indexes...)
	}

	// Single-row documents. platform_config keeps the column name the Node.js
	// implementation uses (`payload`), so a database created by either
	// implementation stays readable by the other.
	statements = append(statements, fmt.Sprintf(`CREATE TABLE IF NOT EXISTS mcp_platform.platform_config (
  id         integer     PRIMARY KEY CHECK (id = 1),
  payload    jsonb       NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now()
)`))
	// Platform-managed SSH deploy keys: the private key PEM lives in
	// payload->>'privateKey', row id `deploy` is the platform-wide fallback and
	// `repo:<repositoryId>` is a repository's own key.
	statements = append(statements, entityTableDDL("mcp_platform.ssh_deploy_key"))

	auditTable := configvalue.FirstNonEmpty(options.AuditTable, contracts.AuditEventDefaultTable)
	taskTable := configvalue.FirstNonEmpty(options.TaskRecordTable, contracts.TaskRecordDefaultTable)
	learnedTable := configvalue.FirstNonEmpty(options.LearnedResourceTable, contracts.LearnedResourceDefaultTable)
	snapshotTable := configvalue.FirstNonEmpty(options.GatewaySnapshotTable, contracts.GatewaySnapshotDefaultTable)

	shared, err := sharedTableStatements(sharedTables{
		audit:    auditTable,
		task:     taskTable,
		learned:  learnedTable,
		snapshot: snapshotTable,
	})
	if err != nil {
		return nil, err
	}
	statements = append(statements, shared...)

	partitions, err := contracts.AuditMaintenanceStatements(contracts.AuditMaintenanceOptions{
		Table:              auditTable,
		Now:                options.Now,
		ExistingPartitions: options.ExistingAuditPartitions,
		RetentionDays:      options.AuditRetentionDays,
	})
	if err != nil {
		return nil, err
	}
	statements = append(statements, partitions...)

	return statements, nil
}

type sharedTables struct {
	audit    string
	task     string
	learned  string
	snapshot string
}

// sharedTableStatements generates the shared-table DDL from the contracts, so
// the Manager, the Gateway and the TypeScript implementation cannot drift.
func sharedTableStatements(tables sharedTables) ([]string, error) {
	builders := []func() ([]string, error){
		func() ([]string, error) { return contracts.LearnedResourceStatements(tables.learned) },
		func() ([]string, error) { return contracts.TaskRecordStatements(tables.task) },
		func() ([]string, error) { return contracts.GatewaySnapshotStatements(tables.snapshot) },
		func() ([]string, error) { return contracts.AuditEventStatements(tables.audit) },
	}
	var statements []string
	for _, build := range builders {
		generated, err := build()
		if err != nil {
			return nil, err
		}
		statements = append(statements, generated...)
	}
	return statements, nil
}
