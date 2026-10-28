package config

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/testfixture/pgwire"
)

func TestConfigStoreReadFailureDoesNotInitializeDefaults(t *testing.T) {
	fake := pgwire.New()
	original := []byte(`{"mcpServers":{"protected":{"url":"http://protected/mcp"}},"accessGrants":[]}`)
	fake.SetConfig(original)
	fake.SetReadError(errors.New("injected read outage"))
	store := NewPostgres(fake.Pool(t))
	if _, err := store.Load(context.Background()); err == nil {
		t.Fatal("read failure was treated as initialization")
	}
	if string(fake.Config()) != string(original) {
		t.Fatal("read failure overwrote persisted configuration")
	}
	if got := pgwire.FirstQueryContaining(fake.Queries(), "insert into"); got != "" {
		t.Fatalf("unexpected write after failed read: %s", got)
	}
}

// ---------------------------------------------------------------------------
// Store: defaults and loading
// ---------------------------------------------------------------------------

// TestConfigStoreGetReturnsNonNilDefault covers the in-memory default before any
// load: Get must never return nil, and every map/slice must be usable.
func TestConfigStoreGetReturnsNonNilDefault(t *testing.T) {
	store := NewPostgres(nil) // no database: only the in-memory default is reachable

	config := store.Get()
	if config == nil {
		t.Fatal("Get returned nil before Load")
	}
	if config.MCPServers == nil {
		t.Error("default config has a nil MCPServers map")
	}
	if config.DownstreamAuth == nil {
		t.Error("default config has a nil DownstreamAuth map")
	}
	if len(config.AccessGrants) != 1 {
		t.Fatalf("default accessGrants = %d entries, want 1", len(config.AccessGrants))
	}
	grant := config.AccessGrants[0]
	if grant.SubjectType != "authenticated" || grant.SubjectID != "*" || grant.ServerID != "*" {
		t.Errorf("unexpected default grant: %+v", grant)
	}
	if len(grant.Actions) != 2 || grant.Actions[0] != "discover" || grant.Actions[1] != "call" {
		t.Errorf("unexpected default grant actions: %v", grant.Actions)
	}
	want := contracts.ClaimMapping{
		Username: "preferred_username",
		Email:    "email",
		TenantID: "tenant_id",
		Groups:   "groups",
		Roles:    "realm_access.roles",
	}
	if config.ClaimMapping != want {
		t.Errorf("default claimMapping = %+v, want %+v", config.ClaimMapping, want)
	}

	// The default is built per call, so mutating one result cannot leak into the
	// next (this is the behaviour TS `get()` guarantees with structuredClone).
	config.MCPServers["injected"] = testServer("Injected")
	if _, present := store.Get().MCPServers["injected"]; present {
		t.Error("a mutation of the returned default leaked into the store")
	}
}

// TestConfigStoreLoadCreatesDefaultWhenNoRow mirrors config-store.ts:30-50: an
// empty platform_config table makes Load persist the default and return it.
func TestConfigStoreLoadCreatesDefaultWhenNoRow(t *testing.T) {
	store, fake := newFakeConfigStore(t)

	config := mustLoadConfig(t, store)
	if len(config.MCPServers) != 0 || len(config.AccessGrants) != 1 {
		t.Errorf("unexpected default config: %+v", config)
	}

	queries := fake.Queries()
	if len(queries) == 0 || !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(queries[0])), "SELECT") {
		t.Fatalf("expected a SELECT first, got %v", queries)
	}
	insert := pgwire.FirstQueryContaining(queries, "insert into mcp_platform.platform_config")
	if insert == "" {
		t.Fatalf("expected the default config to be persisted, got %v", queries)
	}
	if !strings.Contains(insert, "ON CONFLICT (id) DO UPDATE") {
		t.Errorf("default save must upsert, got %q", insert)
	}
	if !strings.Contains(insert, "payload") || strings.Contains(insert, "(id, config,") {
		t.Errorf("default save must write the shared `payload` column, got %q", insert)
	}

	persisted := lastPersistedConfig(t, fake)
	if len(persisted.AccessGrants) != 1 || persisted.AccessGrants[0].SubjectType != "authenticated" {
		t.Errorf("persisted default is wrong: %+v", persisted)
	}

	// A second Load on a fresh store reads the row back.
	reloaded := NewPostgres(fake.Pool(t))
	if got := mustLoadConfig(t, reloaded); len(got.AccessGrants) != 1 {
		t.Errorf("reloaded config lost the default grants: %+v", got)
	}
}

// TestConfigStoreLoadReadsExistingRow checks the row path, including the nil-map
// normalisation Load performs (config_store.go:45-50).
func TestConfigStoreLoadReadsExistingRow(t *testing.T) {
	fake := pgwire.New()
	fake.SetConfig([]byte(`{
		"mcpServers": {"weather": {"displayName":"Weather","transport":"http","url":"http://w:8080","enabled":true,"expose":true}},
		"downstreamAuth": {"weather": {"type":"bearer","secretRef":"env:WEATHER_TOKEN"}},
		"accessGrants": [{"subjectType":"user","subjectId":"u1","serverId":"weather","actions":["call"]}],
		"claimMapping": {"username":"preferred_username","email":"email","tenantId":"tenant_id","groups":"groups","roles":"roles"}
	}`))
	store := NewPostgres(fake.Pool(t))

	config := mustLoadConfig(t, store)
	if len(config.MCPServers) != 1 || config.MCPServers["weather"].DisplayName != "Weather" {
		t.Errorf("mcpServers not loaded: %+v", config.MCPServers)
	}
	if config.MCPServers["weather"].Transport != "http" || !config.MCPServers["weather"].Enabled {
		t.Errorf("server fields not loaded: %+v", config.MCPServers["weather"])
	}
	if auth := config.DownstreamAuth["weather"]; auth == nil || auth.Type != "bearer" || auth.SecretRef != "env:WEATHER_TOKEN" {
		t.Errorf("downstreamAuth not loaded: %+v", config.DownstreamAuth)
	}
	if len(config.AccessGrants) != 1 || config.AccessGrants[0].SubjectID != "u1" {
		t.Errorf("accessGrants not loaded: %+v", config.AccessGrants)
	}
	// Reading an existing row must not write.
	for _, query := range fake.Queries() {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(query)), "INSERT") {
			t.Errorf("Load rewrote an existing row: %q", query)
		}
	}

	// A row without the optional maps must be normalised to empty, not nil.
	fake.SetConfig([]byte(`{"accessGrants":[],"claimMapping":{"username":"u","email":"e","tenantId":"t","groups":"g","roles":"r"}}`))
	sparse := NewPostgres(fake.Pool(t))
	sparseConfig := mustLoadConfig(t, sparse)
	if sparseConfig.MCPServers == nil {
		t.Error("Load left MCPServers nil for a row without the key")
	}
	if sparseConfig.DownstreamAuth == nil {
		t.Error("Load left DownstreamAuth nil for a row without the key")
	}
}

// TestConfigStoreGetIsADeepCopy matches the TypeScript contract:
// config-store.ts returns `structuredClone(this.value)`, so a caller cannot
// reach into the store's state. Get() must share no map, slice or pointer with
// the live document — otherwise a caller iterating the result races the next
// SetServer and crashes the process.
func TestConfigStoreGetIsADeepCopy(t *testing.T) {
	store, _ := newFakeConfigStore(t)
	mustLoadConfig(t, store)
	mustSetServer(t, store, "weather", testServer("Weather"))

	config := store.Get()
	config.MCPServers["injected"] = testServer("Injected")
	config.AccessGrants[0].SubjectType = "mutated"
	config.DownstreamAuth["injected"] = &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "env:X"}

	after := store.Get()
	if _, present := after.MCPServers["injected"]; present {
		t.Error("Get() hands out the live mcpServers map")
	}
	if after.AccessGrants[0].SubjectType == "mutated" {
		t.Error("Get() hands out the live accessGrants slice")
	}
	if _, present := after.DownstreamAuth["injected"]; present {
		t.Error("Get() hands out the live downstreamAuth map")
	}
	if server, present := after.MCPServers["weather"]; !present || server.DisplayName != "Weather" {
		t.Errorf("Get() lost the real entry: %+v", after.MCPServers)
	}
}

// TestConfigStoreSaveErrorIsPropagated checks that a database failure surfaces
// to the caller without changing the last committed in-memory value.
func TestConfigStoreSaveErrorIsPropagated(t *testing.T) {
	store, fake := newFakeConfigStore(t)
	mustLoadConfig(t, store)

	fake.SetError(errors.New("injected database failure"))

	err := store.SetServer(context.Background(), "weather", testServer("Weather"))
	if err == nil {
		t.Fatal("SetServer must report a database failure")
	}
	if !strings.Contains(err.Error(), "injected database failure") {
		t.Errorf("unexpected error: %v", err)
	}

	// Persistence failure must not expose the rejected configuration.
	if _, present := store.Get().MCPServers["weather"]; present {
		t.Error("failed mutation became visible in memory")
	}
}

// TestConfigStoreLoadReadsLegacyConfigColumn covers a database an earlier Go
// build created: the row lives in `config`, and reading it must not report an
// empty platform configuration (which the Console shows as "no servers").
func TestConfigStoreLoadReadsLegacyConfigColumn(t *testing.T) {
	store, fake := newFakeConfigStore(t)

	legacy := contracts.PlatformConfig{
		MCPServers: map[string]contracts.McpServerConfig{
			"legacy-1": {DisplayName: "Legacy", Transport: "http", URL: "http://legacy/mcp", Enabled: true, Expose: true},
		},
		DownstreamAuth: map[string]*contracts.DownstreamAuthentication{},
		AccessGrants:   []contracts.AccessGrant{{SubjectType: "authenticated", SubjectID: "*", ServerID: "*", Actions: []string{"discover"}}},
	}
	payload, err := json.Marshal(legacy)
	if err != nil {
		t.Fatalf("marshal legacy config: %v", err)
	}
	fake.SetLegacyConfig(payload)

	config := mustLoadConfig(t, store)
	if _, ok := config.MCPServers["legacy-1"]; !ok {
		t.Fatalf("legacy `config` column was not read: %+v", config.MCPServers)
	}

	// The next write migrates the row to the shared column name.
	if err := store.SetServer(context.Background(), "legacy-1", contracts.McpServerConfig{
		DisplayName: "Legacy", Transport: "http", URL: "http://legacy/mcp", Enabled: true, Expose: true,
	}); err != nil {
		t.Fatalf("SetServer: %v", err)
	}
	insert := pgwire.FirstQueryContaining(fake.Queries(), "insert into mcp_platform.platform_config")
	if !strings.Contains(insert, "(id, payload,") {
		t.Fatalf("write did not target the shared `payload` column: %q", insert)
	}
	if strings.Contains(insert, "(id, config,") {
		t.Fatalf("write still targets the legacy `config` column: %q", insert)
	}
}
