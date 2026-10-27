package ownership

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The two positive int32 keys spell MCPM / WRIT. Advisory locks are scoped to
// the database, matching the fixed mcp_platform schema used by every Manager.
const (
	writerNamespace int32 = 0x4d43504d
	writerResource  int32 = 0x57524954
)

type postgresSession struct{ conn *pgx.Conn }

func acquirePostgres(ctx context.Context, connectionString string) (*postgresSession, error) {
	// Parse through pgxpool even though ownership uses a dedicated connection:
	// DATABASE_URL may include pool_* options that PostgreSQL must not receive.
	cfg, err := pgxpool.ParseConfig(connectionString)
	if err != nil {
		// pgx parse errors can contain the original URL, including its password.
		return nil, errors.New("manager ownership: invalid PostgreSQL connection configuration")
	}
	connection := cfg.ConnConfig.Copy()
	connection.RuntimeParams["application_name"] = "mcp-platform-manager-owner"
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, connection)
	if err != nil {
		return nil, fmt.Errorf("manager ownership: connect PostgreSQL: %w", err)
	}
	session := &postgresSession{conn: conn}
	var locked bool
	err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1::int, $2::int)`, writerNamespace, writerResource).Scan(&locked)
	if err == nil && !locked {
		err = fmt.Errorf("%w: PostgreSQL mcp_platform state", ErrInUse)
	}
	if err != nil {
		closeCtx, cancelClose := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelClose()
		return nil, errors.Join(err, session.Close(closeCtx))
	}
	return session, nil
}

func (s *postgresSession) Check(ctx context.Context) error {
	var held bool
	// Checking pg_locks avoids reacquiring the session lock: PostgreSQL stacks
	// repeated acquisitions. objsubid=2 selects the two-int form of the key.
	err := s.conn.QueryRow(ctx, `SELECT EXISTS (
SELECT 1 FROM pg_locks WHERE locktype = 'advisory' AND pid = pg_backend_pid()
AND classid = $1::int::oid AND objid = $2::int::oid AND objsubid = 2 AND granted AND mode = 'ExclusiveLock'
)`, writerNamespace, writerResource).Scan(&held)
	if err != nil {
		return fmt.Errorf("check PostgreSQL writer session: %w", err)
	}
	if !held {
		return errors.New("PostgreSQL session no longer holds the Manager writer lock")
	}
	return nil
}

func (s *postgresSession) Close(ctx context.Context) error { return s.conn.Close(ctx) }
