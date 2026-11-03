package contracts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The fixture is a frozen golden: it was exported from the TypeScript
// implementation (by the since-removed scripts/export-schema-ddl.ts, which drove
// the real ensurePlatformSchema() through a recording database double) before the
// platform became Go-only. There is no longer anything to regenerate it from, so
// it pins the SQL that existing deployments' databases were created with. These
// tests are the mechanism that keeps the Go DDL from drifting away from that
// historical shape: change the DDL without updating the fixture and they fail.

type schemaFixture struct {
	Note          string `json:"note"`
	GeneratedWith struct {
		Now            string `json:"now"`
		AuditRetention int    `json:"auditRetentionDays"`
		LookbehindDays int    `json:"lookbehindDays"`
		LookaheadDays  int    `json:"lookaheadDays"`
	} `json:"generatedWith"`
	Tables struct {
		Audit           string `json:"audit"`
		GatewaySnapshot string `json:"gatewaySnapshot"`
		LearnedResource string `json:"learnedResource"`
		TaskRecord      string `json:"taskRecord"`
	} `json:"tables"`
	StableStatements         []string `json:"stableStatements"`
	AuditPartitionStatements []string `json:"auditPartitionStatements"`
	SQL                      struct {
		AuditEventInsert     string   `json:"auditEventInsert"`
		AuditRecent          string   `json:"auditRecent"`
		AuditGrant           []string `json:"auditGrant"`
		AuditPartitionList   string   `json:"auditPartitionList"`
		AuditPartitionCreate string   `json:"auditPartitionCreate"`
		GatewaySnapshotRead  string   `json:"gatewaySnapshotRead"`
		GatewaySnapshotWrite string   `json:"gatewaySnapshotWrite"`
		LearnedResourceGrant []string `json:"learnedResourceGrant"`
		TaskRecordGrant      []string `json:"taskRecordGrant"`
	} `json:"sql"`
}

// TestReadWriteSQLMatchesTypeScriptFixture pins the statements the shared
// tables are read and written with.
//
// A DDL that matches while an INSERT writes thirteen of the fourteen columns is
// exactly the bug this catches: the schema looks right, and the write fails or
// silently drops the audit payload only in production.
func TestReadWriteSQLMatchesTypeScriptFixture(t *testing.T) {
	fixture := loadSchemaFixture(t)

	insert, err := AuditEventInsertSQL(AuditEventDefaultTable)
	if err != nil {
		t.Fatalf("AuditEventInsertSQL: %v", err)
	}
	if normalizeSQL(insert) != fixture.SQL.AuditEventInsert {
		t.Errorf("audit insert differs\nwant: %s\ngot:  %s", fixture.SQL.AuditEventInsert, normalizeSQL(insert))
	}
	if len(AuditEventInsertColumns) != 14 {
		t.Errorf("AuditEventInsertColumns has %d columns, want the 14 the TypeScript contract writes",
			len(AuditEventInsertColumns))
	}

	recent, err := AuditRecentSQL(AuditEventDefaultTable)
	if err != nil {
		t.Fatalf("AuditRecentSQL: %v", err)
	}
	if normalizeSQL(recent) != fixture.SQL.AuditRecent {
		t.Errorf("audit recent differs\nwant: %s\ngot:  %s", fixture.SQL.AuditRecent, normalizeSQL(recent))
	}

	list, err := AuditPartitionListSQL(AuditEventDefaultTable)
	if err != nil {
		t.Fatalf("AuditPartitionListSQL: %v", err)
	}
	if normalizeSQL(list) != fixture.SQL.AuditPartitionList {
		t.Errorf("audit partition list differs\nwant: %s\ngot:  %s", fixture.SQL.AuditPartitionList, normalizeSQL(list))
	}

	create, err := CreateAuditPartitionStatement(AuditEventDefaultTable, fixture.GeneratedWith.Now[:10])
	if err != nil {
		t.Fatalf("CreateAuditPartitionStatement: %v", err)
	}
	if normalizeSQL(create) != fixture.SQL.AuditPartitionCreate {
		t.Errorf("audit partition create differs\nwant: %s\ngot:  %s", fixture.SQL.AuditPartitionCreate, normalizeSQL(create))
	}

	auditGrants, err := AuditGrantSQL(AuditEventDefaultTable, "mcp_gateway")
	if err != nil {
		t.Fatalf("AuditGrantSQL: %v", err)
	}
	assertSameStatements(t, "audit grants", fixture.SQL.AuditGrant, auditGrants)

	taskGrants, err := TaskRecordGrantSQL(TaskRecordDefaultTable, "mcp_gateway")
	if err != nil {
		t.Fatalf("TaskRecordGrantSQL: %v", err)
	}
	assertSameStatements(t, "task_record grants", fixture.SQL.TaskRecordGrant, taskGrants)

	learnedGrants, err := LearnedResourceGrantSQL(LearnedResourceDefaultTable, "mcp_gateway")
	if err != nil {
		t.Fatalf("LearnedResourceGrantSQL: %v", err)
	}
	assertSameStatements(t, "legacy learned_resource grants", fixture.SQL.LearnedResourceGrant, learnedGrants[:len(fixture.SQL.LearnedResourceGrant)])

	read, err := GatewaySnapshotReadSQL(GatewaySnapshotDefaultTable)
	if err != nil {
		t.Fatalf("GatewaySnapshotReadSQL: %v", err)
	}
	if normalizeSQL(read) != fixture.SQL.GatewaySnapshotRead {
		t.Errorf("snapshot read differs\nwant: %s\ngot:  %s", fixture.SQL.GatewaySnapshotRead, normalizeSQL(read))
	}
	write, err := GatewaySnapshotWriteSQL(GatewaySnapshotDefaultTable)
	if err != nil {
		t.Fatalf("GatewaySnapshotWriteSQL: %v", err)
	}
	if normalizeSQL(write) != fixture.SQL.GatewaySnapshotWrite {
		t.Errorf("snapshot write differs\nwant: %s\ngot:  %s", fixture.SQL.GatewaySnapshotWrite, normalizeSQL(write))
	}
}

func loadSchemaFixture(t *testing.T) schemaFixture {
	t.Helper()
	path := filepath.Join("testdata", "schema-ddl.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v (frozen golden fixture; it is checked in and has no generator any more)", path, err)
	}
	var fixture schemaFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return fixture
}

// normalizeSQL collapses whitespace so the comparison is about the SQL the
// database sees, not about how each implementation happens to lay it out.
func normalizeSQL(statement string) string {
	return strings.Join(strings.Fields(statement), " ")
}

func normalizeAll(statements []string) []string {
	normalized := make([]string, 0, len(statements))
	for _, statement := range statements {
		normalized = append(normalized, normalizeSQL(statement))
	}
	return normalized
}

// fixtureStatementsFor collects the fixture statements that mention a table.
func fixtureStatementsFor(fixture schemaFixture, fragment string) []string {
	var matched []string
	for _, statement := range fixture.StableStatements {
		if strings.Contains(statement, fragment) {
			matched = append(matched, statement)
		}
	}
	return matched
}

func assertSameStatements(t *testing.T, label string, want, got []string) {
	t.Helper()
	want = normalizeAll(want)
	got = normalizeAll(got)
	if len(want) != len(got) {
		t.Fatalf("%s: %d statements from the TypeScript fixture, %d from Go\nwant: %v\ngot:  %v",
			label, len(want), len(got), want, got)
	}
	for index := range want {
		if want[index] != got[index] {
			t.Errorf("%s: statement %d differs\nwant: %s\ngot:  %s", label, index, want[index], got[index])
		}
	}
}

func TestSharedSchemaMatchesTypeScriptFixture(t *testing.T) {
	fixture := loadSchemaFixture(t)

	// The fixture's default table names must be the constants Go defaults to,
	// otherwise the comparison below would silently compare different tables.
	if fixture.Tables.Audit != AuditEventDefaultTable ||
		fixture.Tables.GatewaySnapshot != GatewaySnapshotDefaultTable ||
		fixture.Tables.LearnedResource != LearnedResourceDefaultTable ||
		fixture.Tables.TaskRecord != TaskRecordDefaultTable {
		t.Fatalf("fixture table defaults %+v do not match the Go constants", fixture.Tables)
	}

	groups := []struct {
		label    string
		fragment string
		build    func() ([]string, error)
	}{
		{"learned_resource", "learned_resource", func() ([]string, error) {
			return LearnedResourceStatements(LearnedResourceDefaultTable)
		}},
		{"task_record", "task_record", func() ([]string, error) {
			return TaskRecordStatements(TaskRecordDefaultTable)
		}},
		{"gateway_snapshot", "gateway_snapshot", func() ([]string, error) {
			return GatewaySnapshotStatements(GatewaySnapshotDefaultTable)
		}},
		{"audit_event", "audit_event", func() ([]string, error) {
			return AuditEventStatements(AuditEventDefaultTable)
		}},
	}

	for _, group := range groups {
		generated, err := group.build()
		if err != nil {
			t.Fatalf("%s: %v", group.label, err)
		}
		// Every group emits its own CREATE SCHEMA, which carries no table name
		// and so is not part of the fragment match.
		expected := append([]string{"CREATE SCHEMA IF NOT EXISTS mcp_platform"},
			fixtureStatementsFor(fixture, group.fragment)...)
		if group.label == "learned_resource" {
			// Runtime ownership appends its own table without changing the frozen
			// server-only schema or requiring a primary-key migration.
			generated = generated[:len(expected)]
		}
		assertSameStatements(t, group.label, expected, generated)
	}
}

func TestSharedSchemaStatementsCoverEveryGroup(t *testing.T) {
	statements, err := SharedSchemaStatements()
	if err != nil {
		t.Fatalf("SharedSchemaStatements: %v", err)
	}
	for _, want := range []string{
		"learned_resource", "task_record", "gateway_snapshot", "audit_event",
	} {
		found := false
		for _, statement := range statements {
			if strings.Contains(statement, want) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("SharedSchemaStatements() has no statement for %s", want)
		}
	}
	if count := strings.Count(strings.Join(statements, "\n"), "CREATE SCHEMA IF NOT EXISTS"); count != 4 {
		t.Errorf("SharedSchemaStatements() emitted %d CREATE SCHEMA statements, want 4", count)
	}
}

func TestAuditPartitionWindowMatchesTypeScriptFixture(t *testing.T) {
	fixture := loadSchemaFixture(t)
	now, err := time.Parse(time.RFC3339, fixture.GeneratedWith.Now)
	if err != nil {
		t.Fatalf("fixture now %q: %v", fixture.GeneratedWith.Now, err)
	}

	// The fixture was generated with the platform defaults for the window, so
	// the Go defaults have to agree with it.
	if fixture.GeneratedWith.LookaheadDays != AuditPartitionLookaheadDays ||
		fixture.GeneratedWith.LookbehindDays != AuditPartitionLookbehindDays {
		t.Fatalf("fixture window -%d..+%d disagrees with the Go defaults -%d..+%d",
			fixture.GeneratedWith.LookbehindDays, fixture.GeneratedWith.LookaheadDays,
			AuditPartitionLookbehindDays, AuditPartitionLookaheadDays)
	}

	statements, err := AuditMaintenanceStatements(AuditMaintenanceOptions{
		Now:           now,
		RetentionDays: IntPtr(fixture.GeneratedWith.AuditRetention),
	})
	if err != nil {
		t.Fatalf("AuditMaintenanceStatements: %v", err)
	}
	assertSameStatements(t, "audit partitions", fixture.AuditPartitionStatements, statements)
}

func TestAuditMaintenanceSkipsExistingAndDropsExpired(t *testing.T) {
	now := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)
	statements, err := AuditMaintenanceStatements(AuditMaintenanceOptions{
		Now: now,
		ExistingPartitions: []string{
			"audit_event_p_20250115", // already materialised
			"audit_event_p_20241101", // older than the 30-day retention
			"audit_event_202601",     // another implementation's monthly partition
			"unrelated_table",        // not ours
		},
		RetentionDays: IntPtr(30),
	})
	if err != nil {
		t.Fatalf("AuditMaintenanceStatements: %v", err)
	}
	joined := strings.Join(statements, "\n")
	if strings.Contains(joined, "audit_event_p_20250115 PARTITION") {
		t.Error("an existing partition was created again")
	}
	if !strings.Contains(joined, "DROP TABLE IF EXISTS mcp_platform.audit_event_p_20241101") {
		t.Errorf("expired partition was not dropped:\n%s", joined)
	}
	if strings.Contains(joined, "DROP TABLE IF EXISTS mcp_platform.audit_event_202601") {
		t.Error("a monthly partition from another naming scheme must not be dropped by day-based retention")
	}
	if strings.Contains(joined, "unrelated_table") {
		t.Error("a foreign relation must not be touched")
	}
	// 8 of the 9 default days remain to be created.
	if got := strings.Count(joined, "PARTITION OF"); got != 8 {
		t.Errorf("created %d partitions, want 8 (one was already materialised)", got)
	}
}

func TestParseAuditPartitionDay(t *testing.T) {
	day, ok := ParseAuditPartitionDay(AuditEventDefaultTable, "audit_event_p_20250115")
	if !ok || day != "2025-01-15" {
		t.Fatalf("ParseAuditPartitionDay = %q, %v; want 2025-01-15, true", day, ok)
	}
	for _, partition := range []string{
		"audit_event_p_2025011",   // too short
		"audit_event_p_202501155", // too long
		"audit_event_p_2025zz15",  // not digits
		"audit_event_p_20251332",  // not a real date
		"audit_event_202501",      // another scheme
		"audit_event_default",
		"other_table_p_20250115",
	} {
		if _, ok := ParseAuditPartitionDay(AuditEventDefaultTable, partition); ok {
			t.Errorf("ParseAuditPartitionDay(%q) accepted a foreign partition name", partition)
		}
	}
}

func TestIdentifierValidation(t *testing.T) {
	for _, table := range []string{
		"mcp_platform.task_record; DROP TABLE x",
		"task record",
		"1task",
		"mcp_platform.task-record",
		"a.b.c",
		"",
	} {
		if _, err := TaskRecordStatements(table); err == nil {
			t.Errorf("TaskRecordStatements(%q) accepted an unsafe identifier", table)
		}
		if _, err := LearnedResourceStatements(table); err == nil {
			t.Errorf("LearnedResourceStatements(%q) accepted an unsafe identifier", table)
		}
		if _, err := AuditEventStatements(table); err == nil {
			t.Errorf("AuditEventStatements(%q) accepted an unsafe identifier", table)
		}
		if _, err := GatewaySnapshotStatements(table); err == nil {
			t.Errorf("GatewaySnapshotStatements(%q) accepted an unsafe identifier", table)
		}
	}

	// A schema-qualified override is legal and rewrites the schema, not just
	// the table name.
	statements, err := LearnedResourceStatements("analytics.learned_resource")
	if err != nil {
		t.Fatalf("LearnedResourceStatements: %v", err)
	}
	joined := strings.Join(statements, "\n")
	if !strings.Contains(joined, "CREATE SCHEMA IF NOT EXISTS analytics") {
		t.Errorf("schema-qualified table did not retarget CREATE SCHEMA:\n%s", joined)
	}
	if !strings.Contains(joined, "CREATE TABLE IF NOT EXISTS analytics.learned_resource") {
		t.Errorf("qualified table name was not preserved:\n%s", joined)
	}

	// Index names must fit PostgreSQL's 63-byte identifier limit, which is why
	// the table name is length-checked.
	long := "mcp_platform." + strings.Repeat("a", 41)
	if _, err := TaskRecordStatements(long); err == nil {
		t.Error("a 41-character table name was accepted")
	}
	if _, err := TaskRecordStatements("mcp_platform." + strings.Repeat("a", 40)); err != nil {
		t.Errorf("a 40-character table name was rejected: %v", err)
	}
}

func TestGrantSQLValidatesRole(t *testing.T) {
	statements, err := TaskRecordGrantSQL(TaskRecordDefaultTable, "mcp_gateway")
	if err != nil {
		t.Fatalf("TaskRecordGrantSQL: %v", err)
	}
	want := []string{
		"GRANT USAGE ON SCHEMA mcp_platform TO mcp_gateway",
		"GRANT SELECT, INSERT, UPDATE, DELETE ON mcp_platform.task_record TO mcp_gateway",
	}
	assertSameStatements(t, "task_record grants", want, statements)

	if _, err := TaskRecordGrantSQL(TaskRecordDefaultTable, "mcp_gateway; DROP TABLE x"); err == nil {
		t.Error("an unsafe role name was accepted")
	}
	if _, err := LearnedResourceGrantSQL(LearnedResourceDefaultTable, "bad role"); err == nil {
		t.Error("an unsafe role name was accepted for learned resources")
	}
}

func TestGatewaySnapshotSQL(t *testing.T) {
	read, err := GatewaySnapshotReadSQL(GatewaySnapshotDefaultTable)
	if err != nil {
		t.Fatalf("GatewaySnapshotReadSQL: %v", err)
	}
	if normalizeSQL(read) != "SELECT revision, checksum, document FROM mcp_platform.gateway_snapshot WHERE id = 1" {
		t.Errorf("read SQL = %s", normalizeSQL(read))
	}
	write, err := GatewaySnapshotWriteSQL(GatewaySnapshotDefaultTable)
	if err != nil {
		t.Fatalf("GatewaySnapshotWriteSQL: %v", err)
	}
	for _, fragment := range []string{"INSERT INTO mcp_platform.gateway_snapshot", "ON CONFLICT (id) DO UPDATE"} {
		if !strings.Contains(normalizeSQL(write), fragment) {
			t.Errorf("write SQL missing %q: %s", fragment, normalizeSQL(write))
		}
	}
}

func TestShiftAuditDayRejectsGarbage(t *testing.T) {
	if _, err := ShiftAuditDay("2025-13-01", 1); err == nil {
		t.Error("an invalid day was accepted")
	}
	day, err := ShiftAuditDay("2025-12-31", 1)
	if err != nil || day != "2026-01-01" {
		t.Fatalf("ShiftAuditDay = %q, %v; want 2026-01-01", day, err)
	}
}

// TestAuditEventRowMatchesTheColumnOrder pins the argument list of
// AuditEventInsertSQL. Both services write rows through AuditEventRow, so a
// reordered column list would silently store a subject in the timestamp column —
// and because the JSONB payload keeps the whole event, the Console's recent view
// would keep looking correct while every filter and index read garbage.
func TestAuditEventRowMatchesTheColumnOrder(t *testing.T) {
	t.Parallel()
	duration := int64(42)
	event := &AuditEvent{
		Timestamp:  "2025-01-15T00:00:00Z",
		RequestID:  "req-1",
		Subject:    "alice",
		Username:   "alice",
		Action:     "tool.call",
		ServerID:   "srv-1",
		Target:     "echo",
		Allowed:    true,
		DurationMs: &duration,
		Request:    &AuditRequestInfo{Method: "POST", Path: "/mcp/srv-1"},
		Authentication: &AuthenticationAudit{
			Mode: "keycloak", AuthorizationPresent: true, Result: "accepted",
		},
	}

	args, err := AuditEventRow(event, AuditSourceGateway)
	if err != nil {
		t.Fatalf("AuditEventRow: %v", err)
	}
	if len(args) != len(AuditEventInsertColumns) {
		t.Fatalf("args = %d, want one per column (%d)", len(args), len(AuditEventInsertColumns))
	}
	if args[0] != event.Timestamp || args[1] != AuditSourceGateway || args[2] != "req-1" || args[3] != "alice" {
		t.Fatalf("leading args = %#v", args[:4])
	}
	if args[5] != "tool.call" || args[6] != "srv-1" || args[7] != "echo" || args[8] != true {
		t.Fatalf("action/server/target/allowed = %#v", args[5:9])
	}
	if args[9] != int64(42) {
		t.Fatalf("duration = %#v, want 42", args[9])
	}
	if args[10] != nil {
		t.Fatalf("an empty error must be SQL NULL, got %#v", args[10])
	}
	for index, want := range map[int]string{11: `"method":"POST"`, 12: `"mode":"keycloak"`, 13: `"action":"tool.call"`} {
		data, ok := args[index].([]byte)
		if !ok || !strings.Contains(string(data), want) {
			t.Fatalf("arg %d = %#v, want JSON containing %s", index, args[index], want)
		}
	}

	// The caller's source wins; the parameter is only a default.
	explicit := *event
	explicit.Source = AuditSourceManager
	args, err = AuditEventRow(&explicit, AuditSourceGateway)
	if err != nil {
		t.Fatalf("AuditEventRow: %v", err)
	}
	if args[1] != AuditSourceManager {
		t.Fatalf("source = %#v, want the event's own value", args[1])
	}

	// Optional text columns become SQL NULL rather than empty strings, which is
	// what the TypeScript `?? null` produces.
	sparse := &AuditEvent{Timestamp: "t", RequestID: "r", Subject: "s", Action: "a"}
	args, err = AuditEventRow(sparse, AuditSourceGateway)
	if err != nil {
		t.Fatalf("AuditEventRow: %v", err)
	}
	for _, index := range []int{4, 6, 7, 9, 10, 11, 12} {
		if args[index] != nil {
			t.Errorf("arg %d = %#v, want nil", index, args[index])
		}
	}
}
