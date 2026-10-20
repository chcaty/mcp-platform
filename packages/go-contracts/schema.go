package contracts

import (
	"fmt"
	"regexp"
	"strings"
)

// PostgreSQL schema DDL shared by the Manager and the Gateway.
//
// The Manager is the platform's single migration owner; it executes these
// statements on startup. A Gateway replica only probes for the table with
// to_regclass and falls back to the same statements when it is genuinely
// missing, which is what lets a Gateway run under a role with no DDL privilege.
//
// Every statement in this package mirrors the removed packages/contracts/src/*.ts statement for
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
