package postgres

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

// The fixture is a frozen golden: it was exported from the Node.js
// implementation (by the since-removed scripts/export-schema-ddl.ts, which drove
// the real ensurePlatformSchema() through a recording database double) before the
// platform became Go-only. This test proves the Manager's schema is the same
// schema: every statement that historical implementation issued must be issued
// here too, with the same text (modulo whitespace).
//
// A missing statement means a database the other implementation created is read
// as empty; an extra statement means a table nothing else knows about. Both are
// failures, which is why extras have to be listed explicitly below.

type platformFixture struct {
	GeneratedWith struct {
		Now            string `json:"now"`
		AuditRetention int    `json:"auditRetentionDays"`
	} `json:"generatedWith"`
	StableStatements         []string `json:"stableStatements"`
	AuditPartitionStatements []string `json:"auditPartitionStatements"`
}

// goOnlyStatements are the statements this implementation issues that the
// Node.js implementation does not.
//
// Every entry is a deliberate, documented addition rather than an oversight:
// adding a table here is a decision, and this test exists to force it to be one.
var goOnlyStatements = []string{
	// Scoped model-client credentials replace personal management accounts.
	"CREATE TABLE IF NOT EXISTS mcp_platform.authorization_codes ( id text PRIMARY KEY, payload jsonb NOT NULL, updated_at timestamptz NOT NULL DEFAULT now() )",
	// Source-qualified software releases retain immutable artifact evidence.
	"CREATE TABLE IF NOT EXISTS mcp_platform.release_versions ( id text PRIMARY KEY, payload jsonb NOT NULL, updated_at timestamptz NOT NULL DEFAULT now() )",
	// The Node.js Manager keeps local runtime config overrides in a JSON file;
	// the Go port persists them in the shared database instead.
	"CREATE TABLE IF NOT EXISTS mcp_platform.local_runtime_config ( id text PRIMARY KEY, payload jsonb NOT NULL, updated_at timestamptz NOT NULL DEFAULT now() )",
	// Generated resources now retain their producing runtime and independent TTL.
	// A separate table preserves the historical server-only table and primary key.
	"CREATE TABLE IF NOT EXISTS mcp_platform.learned_resource_target ( resource_key bytea NOT NULL, server_id text NOT NULL, pod_id text NOT NULL DEFAULT '', target_id text NOT NULL, expires_at timestamptz NOT NULL, updated_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (resource_key, server_id, pod_id, target_id) )",
	"CREATE INDEX IF NOT EXISTS learned_resource_target_expiry_idx ON mcp_platform.learned_resource_target (expires_at)",
}

func loadPlatformFixture(t *testing.T) platformFixture {
	t.Helper()
	// The fixture lives with the shared contracts, next to their Go port.
	path := filepath.Join("..", "..", "..", "..", "..", "packages", "go-contracts", "testdata", "schema-ddl.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v (frozen golden fixture; it is checked in and has no generator any more)", path, err)
	}
	var fixture platformFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return fixture
}

func normalizeStatement(statement string) string {
	return strings.Join(strings.Fields(statement), " ")
}

// multiset counts normalized statements so the comparison is order-independent
// (creation order is an implementation detail) but still exact about content.
func multiset(statements []string) map[string]int {
	counts := make(map[string]int, len(statements))
	for _, statement := range statements {
		counts[normalizeStatement(statement)]++
	}
	return counts
}

func diffCounts(want, got map[string]int) (missing, extra []string) {
	for statement, count := range want {
		if got[statement] < count {
			missing = append(missing, statement)
		}
	}
	for statement, count := range got {
		if want[statement] < count {
			extra = append(extra, statement)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	return missing, extra
}

func TestPlatformSchemaMatchesTypeScriptFixture(t *testing.T) {
	fixture := loadPlatformFixture(t)
	now, err := time.Parse(time.RFC3339, fixture.GeneratedWith.Now)
	if err != nil {
		t.Fatalf("fixture now %q: %v", fixture.GeneratedWith.Now, err)
	}

	generated, err := PlatformStatements(PlatformSchemaOptions{
		Now:                now,
		AuditRetentionDays: contracts.IntPtr(fixture.GeneratedWith.AuditRetention),
	})
	if err != nil {
		t.Fatalf("PlatformStatements: %v", err)
	}

	expected := append(append([]string{}, fixture.StableStatements...), fixture.AuditPartitionStatements...)
	// The fixture is generated with no pre-existing partitions, so the Go
	// planner emits the whole window; the extras are the documented additions.
	want := multiset(append(expected, goOnlyStatements...))

	missing, extra := diffCounts(want, multiset(generated))
	if len(missing) > 0 {
		t.Errorf("statements the TypeScript implementation issues that Go does not (%d):\n  %s",
			len(missing), strings.Join(missing, "\n  "))
	}
	if len(extra) > 0 {
		t.Errorf("statements Go issues that the TypeScript implementation does not (%d):\n  %s\n"+
			"add a deliberate entry to goOnlyStatements if that is intended",
			len(extra), strings.Join(extra, "\n  "))
	}
}

func TestPlatformSchemaDoesNotRecreateExistingPartitions(t *testing.T) {
	// Startup runs the plan on every boot, so a partition that already exists
	// must not be created again.
	now := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)
	first, err := PlatformStatements(PlatformSchemaOptions{Now: now, AuditRetentionDays: contracts.IntPtr(30)})
	if err != nil {
		t.Fatalf("PlatformStatements: %v", err)
	}

	var existing []string
	for _, statement := range first {
		if partition, ok := partitionNameOf(statement); ok {
			existing = append(existing, stripSchema(partition))
		}
	}
	if len(existing) != 9 {
		t.Fatalf("expected the 9-day default window, got %d partitions", len(existing))
	}

	second, err := PlatformStatements(PlatformSchemaOptions{
		Now:                     now,
		AuditRetentionDays:      contracts.IntPtr(30),
		ExistingAuditPartitions: existing,
	})
	if err != nil {
		t.Fatalf("PlatformStatements (second pass): %v", err)
	}
	for _, statement := range second {
		if _, ok := partitionNameOf(statement); ok {
			t.Errorf("an existing partition was created again: %s", normalizeStatement(statement))
		}
	}
}

// partitionNameOf reports the qualified relation name a CREATE PARTITION
// statement attaches, if the statement is one.
func partitionNameOf(statement string) (string, bool) {
	fields := strings.Fields(statement)
	if len(fields) < 6 || !strings.Contains(statement, "PARTITION OF ") {
		return "", false
	}
	// CREATE TABLE IF NOT EXISTS <name> PARTITION OF <parent> ...
	return fields[5], true
}

func stripSchema(qualified string) string {
	if index := strings.LastIndex(qualified, "."); index >= 0 {
		return qualified[index+1:]
	}
	return qualified
}

func TestEntityTablesUseTheSharedPayloadShape(t *testing.T) {
	// Every document-backed table shares (id, payload, updated_at); its indexes
	// are JSONB expression indexes over that payload, which is what keeps the
	// document the single source of truth instead of drifting columns.
	for _, table := range EntityTables() {
		if !strings.Contains(entityTableDDL(table.Table), "payload    jsonb       NOT NULL") {
			t.Errorf("%s does not use the shared payload shape", table.Table)
		}
		for _, index := range table.Indexes {
			if !strings.Contains(index, "ON "+table.Table) {
				t.Errorf("index %q does not target %s", index, table.Table)
			}
			// PostgreSQL creates the index in the table's schema and rejects a
			// schema-qualified index *name* (the table may stay qualified).
			fields := strings.Fields(index)
			if len(fields) < 6 {
				t.Errorf("index %q is malformed", index)
				continue
			}
			if name := fields[5]; strings.Contains(name, ".") {
				t.Errorf("index name %q must not be schema-qualified", name)
			}
		}
	}
}

func TestNoLegacyTableNamesRemain(t *testing.T) {
	// The tables an earlier Go build created under different names. Creating any
	// of them again would resurrect the split-brain schema this change removes.
	legacy := []string{
		"mcp_platform.repositories",
		"mcp_platform.documents",
		"mcp_platform.mcp_learned_resource",
	}
	statements, err := PlatformStatements(PlatformSchemaOptions{AuditRetentionDays: contracts.IntPtr(30)})
	if err != nil {
		t.Fatalf("PlatformStatements: %v", err)
	}
	joined := strings.Join(statements, "\n")
	for _, table := range legacy {
		if strings.Contains(joined, "CREATE TABLE IF NOT EXISTS "+table+" ") {
			t.Errorf("the plan still creates the legacy table %s", table)
		}
	}
	// ssh_keys was the earlier name; ssh_deploy_key is the shared one.
	if strings.Contains(joined, "mcp_platform.ssh_keys") {
		t.Error("the plan still creates mcp_platform.ssh_keys instead of ssh_deploy_key")
	}
	if !strings.Contains(joined, "CREATE TABLE IF NOT EXISTS mcp_platform.ssh_deploy_key ") {
		t.Error("the plan does not create mcp_platform.ssh_deploy_key")
	}
}
