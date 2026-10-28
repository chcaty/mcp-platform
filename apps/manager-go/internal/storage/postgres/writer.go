package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// restrictWriter prevents new pool work after ownership loss, even when the
// operation has a detached cleanup context. It does not fence a transaction
// already acquired before the loss; Manager remains a single-replica service.
func restrictWriter(cfg *pgxpool.Config, lifetime context.Context) {
	if lifetime == nil {
		return
	}
	cfg.BeforeConnect = func(context.Context, *pgx.ConnConfig) error {
		return context.Cause(lifetime)
	}
	cfg.PrepareConn = func(context.Context, *pgx.Conn) (bool, error) {
		err := context.Cause(lifetime)
		return err == nil, err
	}
}
