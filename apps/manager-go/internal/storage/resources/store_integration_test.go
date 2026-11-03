package resources

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/contracts"
)

// The DSN must name a disposable test database. Cleanup removes only this test's
// random key, so the Manager and Gateway suites can share a temporary database.
func TestRuntimeResourcePostgresRoundTrip(t *testing.T) {
	dsn := os.Getenv("MANAGER_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("MANAGER_TEST_POSTGRES_DSN is not set")
	}
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	statements, err := contracts.LearnedResourceStatements(contracts.LearnedResourceDefaultTable)
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range statements {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	digest := sha256.Sum256([]byte(fmt.Sprint(time.Now().UnixNano())))
	key := hex.EncodeToString(digest[:])
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		for _, table := range []string{"mcp_platform.learned_resource", "mcp_platform.learned_resource_target"} {
			if _, err := pool.Exec(cleanup, "DELETE FROM "+table+" WHERE resource_key=$1", digest[:]); err != nil {
				t.Error(err)
			}
		}
	})
	store := New(pool)
	entries := []contracts.LearnedResourceEntry{
		{Key: key, ServerID: "server", TTLMS: 60000},
		{Key: key, ServerID: "server", PodID: "a", TargetID: strings.Repeat("a", 43), TTLMS: 60000},
		{Key: key, ServerID: "server", PodID: "b", TargetID: strings.Repeat("b", 43), TTLMS: 60000},
	}
	if err := store.Remember(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	owners, err := New(pool).Targets(t.Context(), key)
	if err != nil || len(owners) != 2 || owners[1].PodID != "b" || owners[1].TargetID != entries[2].TargetID {
		t.Fatalf("owners=%v err=%v", owners, err)
	}
	ids, err := store.Owners(t.Context(), key)
	if err != nil || len(ids) != 1 || ids[0] != "server" {
		t.Fatalf("legacy IDs=%v err=%v", ids, err)
	}
}
