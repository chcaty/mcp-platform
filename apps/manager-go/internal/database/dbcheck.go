package database

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"slices"

	"github.com/mcp-platform/contracts"
)

// Schema inspection: what the platform expects, versus what a database has.
//
// It exists because schema drift between the two implementations is silent by
// construction — a missing column reads as "no data", not as an error — and
// because the fixture-backed contract tests prove the *expected* schema is
// right without proving any particular database matches it.

// SchemaDiff is one discrepancy between the expected schema and a database.
type SchemaDiff struct {
	// Object is the table, index or column the difference concerns.
	Object string
	// Issue says what is wrong, in the operator's terms.
	Issue string
}

var (
	createTablePattern = regexp.MustCompile(`(?i)^CREATE TABLE IF NOT EXISTS ([A-Za-z_][\w.]*)`)
	createIndexPattern = regexp.MustCompile(`(?i)^CREATE INDEX IF NOT EXISTS ([A-Za-z_][\w]*)\s+ON\s+([A-Za-z_][\w.]*)`)
)

// SchemaExpectation is the object list a database is checked against.
type SchemaExpectation struct {
	Tables  []string
	Indexes map[string]string // index name -> table
}

// ExpectedSchema derives the tables and indexes the platform creates from the
// same statement list the migration runs, so the expectation cannot drift from
// the DDL.
func ExpectedSchema() (SchemaExpectation, error) {
	statements, err := PlatformStatements(PlatformSchemaOptions{})
	if err != nil {
		return SchemaExpectation{}, err
	}
	expectation := SchemaExpectation{Indexes: map[string]string{}}
	for _, statement := range statements {
		normalized := strings.Join(strings.Fields(statement), " ")
		if match := createTablePattern.FindStringSubmatch(normalized); match != nil {
			expectation.Tables = append(expectation.Tables, match[1])
			continue
		}
		if match := createIndexPattern.FindStringSubmatch(normalized); match != nil {
			expectation.Indexes[match[1]] = match[2]
		}
	}
	// Versioned Go-only migrations are not part of PlatformStatements, but they
	// are just as required for a working Manager installation.
	expectation.Tables = append(expectation.Tables,
		"mcp_platform.management_accounts",
		"mcp_platform.management_account_mcps",
		"mcp_platform.management_sessions",
	)
	expectation.Indexes["management_sessions_account_idx"] = "mcp_platform.management_sessions"
	expectation.Indexes["management_sessions_expiry_idx"] = "mcp_platform.management_sessions"
	sort.Strings(expectation.Tables)
	return expectation, nil
}

// CheckSchema compares the expected platform schema against the connected
// database and returns every difference it finds, ordered for reading.
//
// It reports only, never repairs: a missing index is a performance problem, and
// a missing column is a data problem, but neither is something to fix behind an
// operator's back.
func (db *DB) CheckSchema(ctx context.Context) ([]SchemaDiff, error) {
	expectation, err := ExpectedSchema()
	if err != nil {
		return nil, err
	}

	tables, err := db.existingTables(ctx)
	if err != nil {
		return nil, err
	}
	indexes, err := db.existingIndexes(ctx)
	if err != nil {
		return nil, err
	}

	var diffs []SchemaDiff
	for _, table := range expectation.Tables {
		if !tables[table] {
			diffs = append(diffs, SchemaDiff{Object: table, Issue: "table is missing"})
		}
	}

	indexNames := make([]string, 0, len(expectation.Indexes))
	for name := range expectation.Indexes {
		indexNames = append(indexNames, name)
	}
	sort.Strings(indexNames)
	for _, name := range indexNames {
		if !indexes[name] {
			diffs = append(diffs, SchemaDiff{
				Object: name,
				Issue:  fmt.Sprintf("index is missing on %s", expectation.Indexes[name]),
			})
		}
	}

	// platform_config is the one table whose column name changed between the two
	// implementations, so it is worth naming explicitly.
	if ok, err := db.columnExists(ctx, "mcp_platform.platform_config", "payload"); err != nil {
		return nil, err
	} else if !ok {
		diffs = append(diffs, SchemaDiff{
			Object: "mcp_platform.platform_config.payload",
			Issue:  "column is missing (an older schema used `config`; the row is read from it but every write needs `payload`)",
		})
	}

	legacy, err := db.LegacyObjects(ctx)
	if err != nil {
		return nil, err
	}
	for _, object := range legacy {
		diffs = append(diffs, SchemaDiff{Object: object, Issue: "no longer used by this platform; drop it once you are sure it holds nothing you need"})
	}

	// The rolling window has to cover today, or an audit insert lands outside
	// every partition and fails.
	if partitions, err := db.AuditPartitions(ctx); err == nil {
		today := contracts.AuditPartitionDay(time.Now())
		name, err := contracts.AuditPartitionName(contracts.AuditEventDefaultTable, today)
		if err == nil && !slices.Contains(partitions, name) {
			diffs = append(diffs, SchemaDiff{
				Object: name,
				Issue:  "today's audit partition is missing",
			})
		}
	}

	sort.Slice(diffs, func(i, j int) bool { return diffs[i].Object < diffs[j].Object })
	return diffs, nil
}

func (db *DB) existingTables(ctx context.Context) (map[string]bool, error) {
	rows, err := db.Pool.Query(ctx, `SELECT table_schema || '.' || table_name
FROM information_schema.tables WHERE table_schema NOT IN ('pg_catalog', 'information_schema')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		found[name] = true
	}
	return found, rows.Err()
}

func (db *DB) existingIndexes(ctx context.Context) (map[string]bool, error) {
	rows, err := db.Pool.Query(ctx, `SELECT indexname FROM pg_indexes
WHERE schemaname NOT IN ('pg_catalog', 'information_schema')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		found[name] = true
	}
	return found, rows.Err()
}
