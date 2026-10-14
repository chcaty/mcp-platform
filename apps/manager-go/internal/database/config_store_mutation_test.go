package database

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

// ---------------------------------------------------------------------------
// ConfigStore: CRUD
// ---------------------------------------------------------------------------

// TestConfigStoreSetServerInsertThenUpdate covers the insert/update pair and
// asserts that a second write for the same id does not disturb other entities.
func TestConfigStoreSetServerInsertThenUpdate(t *testing.T) {
	store, fake := newFakeConfigStore(t)
	mustLoadConfig(t, store)
	// Load itself persists the default row; count only the writes that follow.
	afterLoad := len(fake.recorded())

	mustSetServer(t, store, "weather", testServer("Weather"))
	mustSetServer(t, store, "github", testServer("GitHub"))

	config := store.Get()
	if len(config.MCPServers) != 2 {
		t.Fatalf("expected 2 servers, got %+v", config.MCPServers)
	}
	if config.MCPServers["weather"].DisplayName != "Weather" {
		t.Errorf("weather not stored: %+v", config.MCPServers["weather"])
	}

	// Update: only the named entity changes.
	updated := testServer("Weather v2")
	updated.Headers = map[string]string{"X-Tenant": "acme"}
	mustSetServer(t, store, "weather", updated)

	config = store.Get()
	if got := config.MCPServers["weather"].DisplayName; got != "Weather v2" {
		t.Errorf("update did not land: %q", got)
	}
	if got := config.MCPServers["weather"].Headers["X-Tenant"]; got != "acme" {
		t.Errorf("update lost headers: %q", got)
	}
	if len(config.MCPServers) != 2 {
		t.Errorf("update changed the entity count: %+v", config.MCPServers)
	}
	if got := config.MCPServers["github"].DisplayName; got != "GitHub" {
		t.Errorf("update clobbered an unrelated entity: %q", got)
	}

	// Every write went to the single-row upsert, and the row's updated_at is
	// refreshed by the statement (the TS store does the same, config-store.ts:107).
	writes := 0
	for _, query := range fake.recorded()[afterLoad:] {
		if strings.Contains(strings.ToLower(query), "insert into mcp_platform.platform_config") {
			writes++
			if !strings.Contains(query, "updated_at = now()") {
				t.Errorf("upsert does not refresh updated_at: %q", query)
			}
		}
	}
	// Three SetServer calls above: weather, github, weather again.
	if writes != 3 {
		t.Errorf("expected 3 upserts, got %d", writes)
	}

	persisted := lastPersistedConfig(t, fake)
	if len(persisted.MCPServers) != 2 || persisted.MCPServers["weather"].DisplayName != "Weather v2" {
		t.Errorf("persisted document is stale: %+v", persisted.MCPServers)
	}
	if persisted.MCPServers["github"].DisplayName != "GitHub" {
		t.Error("persisted document lost an unrelated entity")
	}
}

// TestConfigStoreDeleteServer removes a server together with its downstream
// authentication and its access grants (config_store.go:83-103).
func TestConfigStoreDeleteServer(t *testing.T) {
	store, fake := newFakeConfigStore(t)
	mustLoadConfig(t, store)
	mustSetServer(t, store, "weather", testServer("Weather"))
	mustSetServer(t, store, "github", testServer("GitHub"))

	ctx := context.Background()
	if err := store.SetDownstreamAuth(ctx, "weather", &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "env:W"}); err != nil {
		t.Fatalf("SetDownstreamAuth: %v", err)
	}
	if err := store.SetAccessGrants(ctx, []contracts.AccessGrant{
		{SubjectType: "user", SubjectID: "u1", ServerID: "weather", Actions: []string{"call"}},
		{SubjectType: "user", SubjectID: "u2", ServerID: "github", Actions: []string{"call"}},
		{SubjectType: "authenticated", SubjectID: "*", ServerID: "*", Actions: []string{"discover"}},
	}); err != nil {
		t.Fatalf("SetAccessGrants: %v", err)
	}

	if err := store.DeleteServer(ctx, "weather"); err != nil {
		t.Fatalf("DeleteServer(weather): %v", err)
	}

	config := store.Get()
	if _, present := config.MCPServers["weather"]; present {
		t.Error("DeleteServer left the server behind")
	}
	if _, present := config.DownstreamAuth["weather"]; present {
		t.Error("DeleteServer left the downstream authentication behind")
	}
	for _, grant := range config.AccessGrants {
		if grant.ServerID == "weather" {
			t.Errorf("DeleteServer left a grant for the removed server: %+v", grant)
		}
	}
	if len(config.AccessGrants) != 2 {
		t.Errorf("expected 2 remaining grants, got %+v", config.AccessGrants)
	}
	if _, present := config.MCPServers["github"]; !present {
		t.Error("DeleteServer removed an unrelated server")
	}

	persisted := lastPersistedConfig(t, fake)
	if _, present := persisted.MCPServers["weather"]; present {
		t.Error("persisted document still contains the deleted server")
	}

	// Deleting a missing id is a no-op, not an error.
	before := len(store.Get().MCPServers)
	if err := store.DeleteServer(ctx, "does-not-exist"); err != nil {
		t.Fatalf("DeleteServer(missing): %v", err)
	}
	if got := len(store.Get().MCPServers); got != before {
		t.Errorf("deleting a missing id changed the document: %d != %d", got, before)
	}
}

// TestConfigStoreDeleteServerBeforeLoadIsNoop pins the one db-free early return
// (config_store.go:85-88): with no loaded document there is nothing to delete,
// and the nil pool must not be touched.
func TestConfigStoreDeleteServerBeforeLoadIsNoop(t *testing.T) {
	store := NewConfigStore(nil)
	if err := store.DeleteServer(context.Background(), "weather"); err != nil {
		t.Fatalf("DeleteServer on an unloaded store: %v", err)
	}
}

// TestConfigStoreSetAccessGrantsReplacesList checks the wholesale replacement
// semantics and the round-trip through the database.
func TestConfigStoreSetAccessGrantsReplacesList(t *testing.T) {
	store, fake := newFakeConfigStore(t)
	mustLoadConfig(t, store)

	grants := []contracts.AccessGrant{
		{SubjectType: "group", SubjectID: "platform-eng", ServerID: "weather", Actions: []string{"discover", "call"}},
		{SubjectType: "role", SubjectID: "mcp-admin", ServerID: "*", Actions: []string{"manage"}},
	}
	if err := store.SetAccessGrants(context.Background(), grants); err != nil {
		t.Fatalf("SetAccessGrants: %v", err)
	}
	got := store.Get().AccessGrants
	if len(got) != 2 || got[0].SubjectType != "group" || got[1].Actions[0] != "manage" {
		t.Fatalf("grants not applied: %+v", got)
	}

	// Replacement, not merge: the packaged default must be gone.
	for _, grant := range got {
		if grant.SubjectType == "authenticated" && grant.SubjectID == "*" {
			t.Error("SetAccessGrants merged instead of replacing")
		}
	}

	persisted := lastPersistedConfig(t, fake)
	if len(persisted.AccessGrants) != 2 || persisted.AccessGrants[0].SubjectID != "platform-eng" {
		t.Errorf("persisted grants are wrong: %+v", persisted.AccessGrants)
	}
	if got[0].Actions[0] != "discover" || got[0].Actions[1] != "call" {
		t.Errorf("action order changed: %v", got[0].Actions)
	}
}

// TestConfigStoreSetDownstreamAuthRoundTrip covers the
// map[string]*contracts.DownstreamAuthentication typing, the persisted
// secretRef, and the nil/cleared case.
func TestConfigStoreSetDownstreamAuthRoundTrip(t *testing.T) {
	store, fake := newFakeConfigStore(t)
	mustLoadConfig(t, store)
	ctx := context.Background()

	bearer := &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "env:WEATHER_TOKEN"}
	apiKey := &contracts.DownstreamAuthentication{Type: "api-key", SecretRef: "file:/run/secrets/github", Header: "X-API-Key"}
	if err := store.SetDownstreamAuth(ctx, "weather", bearer); err != nil {
		t.Fatalf("SetDownstreamAuth(weather): %v", err)
	}
	if err := store.SetDownstreamAuth(ctx, "github", apiKey); err != nil {
		t.Fatalf("SetDownstreamAuth(github): %v", err)
	}

	auths := store.Get().DownstreamAuth
	if len(auths) != 2 {
		t.Fatalf("expected 2 auth entries, got %+v", auths)
	}
	if auths["weather"] == nil || auths["weather"].SecretRef != "env:WEATHER_TOKEN" {
		t.Errorf("bearer auth not stored: %+v", auths["weather"])
	}
	if auths["github"] == nil || auths["github"].Header != "X-API-Key" || auths["github"].Type != "api-key" {
		t.Errorf("api-key auth not stored: %+v", auths["github"])
	}

	// The persisted JSON must carry the camelCase secretRef the Console and the
	// Gateway read.
	payload := fake.storedConfig()
	if !strings.Contains(string(payload), `"secretRef":"file:/run/secrets/github"`) {
		t.Errorf("persisted payload lost secretRef: %s", payload)
	}
	persisted := lastPersistedConfig(t, fake)
	if persisted.DownstreamAuth["github"] == nil || persisted.DownstreamAuth["github"].Header != "X-API-Key" {
		t.Errorf("persisted downstreamAuth is wrong: %+v", persisted.DownstreamAuth)
	}

	// nil clears the entry (config_store.go:127-131, config-store.ts:90-95).
	if err := store.SetDownstreamAuth(ctx, "weather", nil); err != nil {
		t.Fatalf("SetDownstreamAuth(nil): %v", err)
	}
	auths = store.Get().DownstreamAuth
	if _, present := auths["weather"]; present {
		t.Error("SetDownstreamAuth(nil) did not clear the entry")
	}
	if _, present := auths["github"]; !present {
		t.Error("SetDownstreamAuth(nil) cleared an unrelated entry")
	}
	if persisted := lastPersistedConfig(t, fake); persisted.DownstreamAuth["weather"] != nil {
		t.Error("the cleared entry is still in the persisted document")
	}

	// Setting auth on a store whose document has no auth map at all.
	sparse := NewConfigStore(fake.db(t))
	sparseConfig, err := sparse.Load(ctx)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	sparseConfig.DownstreamAuth = nil // simulate a legacy row without the key
	if err := sparse.SetDownstreamAuth(ctx, "weather", bearer); err != nil {
		t.Fatalf("SetDownstreamAuth on a nil map: %v", err)
	}
	if sparse.Get().DownstreamAuth["weather"] == nil {
		t.Error("SetDownstreamAuth did not initialise a nil map")
	}
}

// ---------------------------------------------------------------------------
// ConfigStore: concurrency
// ---------------------------------------------------------------------------

// TestConfigStoreConcurrentSetServerIsSafe is the ConfigStore concurrency
// contract: N goroutines mutating distinct servers concurrently, every write
// lands, the document is not corrupted, and -race is quiet.
//
// It used to have to run the burst in a child process because the store
// mutated the live MCPServers map under a shallow struct copy, so a concurrent
// marshal raced a concurrent write and killed the process with "concurrent map
// iteration and map write". The store now serialises persistence and hands out
// deep copies, so the burst runs in-process and the contract is asserted
// directly.
func TestConfigStoreConcurrentSetServerIsSafe(t *testing.T) {
	concurrentSetServerBurst(t)
}

// concurrentSetServerBurst mutates distinct servers from N goroutines while
// reading the document back. It crashes the process on the current code; the
// assertions after the burst are the contract the fix must satisfy.
func concurrentSetServerBurst(t *testing.T) {
	store, fake := newFakeConfigStore(t)
	mustLoadConfig(t, store)

	const writers = 32
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var wait sync.WaitGroup
	errs := make(chan error, writers*2)
	for i := 0; i < writers; i++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			id := fmt.Sprintf("server-%02d", index)
			if err := store.SetServer(ctx, id, testServer(id)); err != nil {
				errs <- fmt.Errorf("SetServer(%s): %w", id, err)
				return
			}
			// A concurrent reader must never observe a partially built document.
			for _, server := range store.Get().MCPServers {
				if server.Transport != "http" && server.Transport != "" {
					errs <- fmt.Errorf("reader observed a corrupt entry: %+v", server)
					return
				}
			}
		}(i)
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("%v", err)
	}

	config := store.Get()
	if len(config.MCPServers) != writers {
		t.Errorf("expected %d servers after concurrent writes, got %d", writers, len(config.MCPServers))
	}
	for i := 0; i < writers; i++ {
		id := fmt.Sprintf("server-%02d", i)
		server, present := config.MCPServers[id]
		if !present {
			t.Errorf("write for %s was lost", id)
			continue
		}
		if server.DisplayName != id || !server.Enabled || !server.Expose || server.URL == "" {
			t.Errorf("entry %s is incomplete: %+v", id, server)
		}
	}
	if !json.Valid(fake.storedConfig()) {
		t.Errorf("persisted payload is not valid JSON: %s", fake.storedConfig())
	}
	var persisted contracts.PlatformConfig
	if err := json.Unmarshal(fake.storedConfig(), &persisted); err != nil {
		t.Fatalf("decode persisted configuration: %v", err)
	}
	if !reflect.DeepEqual(persisted.MCPServers, config.MCPServers) {
		t.Fatal("concurrent writes diverged between persisted and live servers")
	}
}
