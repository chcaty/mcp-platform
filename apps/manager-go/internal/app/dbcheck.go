package app

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/mcp-platform/manager/internal/bootstrap"
	"github.com/mcp-platform/manager/internal/database"
)

// CheckDatabase compares the live database against the expected platform schema.
func CheckDatabase(ctx context.Context, logger *slog.Logger) error {
	config, err := bootstrap.Load()
	if err != nil {
		return err
	}
	if strings.TrimSpace(config.DatabaseURL) == "" {
		return fmt.Errorf("DATABASE_URL is not configured; there is no database to check")
	}

	db, err := database.Open(ctx, config.DatabaseURL, database.OpenOptions{
		AuditRetentionDays: &config.AuditRetentionDays,
	})
	if err != nil {
		return err
	}
	defer db.Close()

	diffs, err := db.CheckSchema(ctx)
	if err != nil {
		return err
	}
	if len(diffs) == 0 {
		logger.Info("database schema matches the expected platform schema")
		return nil
	}

	for _, diff := range diffs {
		logger.Warn("schema difference", "object", diff.Object, "issue", diff.Issue)
	}
	return fmt.Errorf("%d schema difference(s) found", len(diffs))
}
