package postgres

import (
	"context"
	"strings"
	"testing"

	"github.com/mcp-platform/manager/internal/testfixture/pgwire"
)

func TestReadOnlyOpenDoesNotMigrateOrSeedState(t *testing.T) {
	server := pgwire.New()
	fixture := server.Pool(t)
	cfg := fixture.Config()
	fixture.Close()
	// Strict would expose any attempted schema initialization against this
	// intentionally empty fixture. Diagnostic connections must only connect.
	db, err := openPool(context.Background(), cfg, OpenOptions{ReadOnly: true, Strict: true})
	if err != nil {
		t.Fatalf("open diagnostic connection: %v", err)
	}
	t.Cleanup(db.Close)
	if got := db.Pool.Config().ConnConfig.RuntimeParams["default_transaction_read_only"]; got != "on" {
		t.Fatalf("diagnostic connection is not read-only at the server: %q", got)
	}
	for _, query := range server.Queries() {
		normalized := strings.ToUpper(strings.TrimSpace(query))
		for _, prefix := range []string{"CREATE", "ALTER", "DROP", "INSERT", "UPDATE", "DELETE", "TRUNCATE"} {
			if strings.HasPrefix(normalized, prefix) {
				t.Errorf("opening a diagnostic connection issued a mutation: %s", query)
			}
		}
	}
}

func TestOpenRedactsInvalidConnectionURL(t *testing.T) {
	_, err := Open(context.Background(), "postgres://user:must-not-appear@[::bad", OpenOptions{})
	if err == nil || strings.Contains(err.Error(), "must-not-appear") {
		t.Fatalf("invalid URL must fail without disclosing the password: %v", err)
	}
}
