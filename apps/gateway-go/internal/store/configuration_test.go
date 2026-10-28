package store

import (
	"context"
	"strings"
	"testing"
)

func TestInvalidDatabaseConfigurationDoesNotDiscloseCredentials(t *testing.T) {
	// A missing @ makes the intended password look like a port. pgx can mask
	// recognizable passwords, but cannot safely infer credentials here.
	const invalid = "postgres://user:private-password"
	for name, open := range map[string]func() error{
		"tasks": func() error {
			_, err := NewPostgresTaskStore(context.Background(), invalid, "mcp_platform.task_record", false)
			return err
		},
		"resources": func() error {
			_, err := NewPostgresLearnedResourceStore(context.Background(), PostgresLearnedResourceStoreOptions{ConnectionString: invalid})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := open()
			if err == nil || strings.Contains(err.Error(), "private-password") {
				t.Fatalf("invalid database configuration was not safely rejected: %v", err)
			}
		})
	}
}
