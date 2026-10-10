package accounts

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/manager/internal/accounts/accountdb"
)

// PostgresRepository adapts sqlc-generated queries to the domain repository.
// SQL and row scanning remain generated; this file only maps persistence rows
// to account-domain values and owns transaction boundaries.
type PostgresRepository struct {
	pool    *pgxpool.Pool
	queries *accountdb.Queries
}

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool, queries: accountdb.New(pool)}
}

func (r *PostgresRepository) Load(context.Context) error { return nil }

func (r *PostgresRepository) Transact(ctx context.Context, operation func(Store) error) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := operation(&postgresStore{queries: r.queries.WithTx(tx)}); err != nil {
		return err
	}
	return translatePostgresError(tx.Commit(ctx))
}

func (r *PostgresRepository) store() *postgresStore { return &postgresStore{queries: r.queries} }

func (r *PostgresRepository) CountAccounts(ctx context.Context) (int64, error) {
	return r.store().CountAccounts(ctx)
}
func (r *PostgresRepository) ListAccounts(ctx context.Context) ([]storedAccount, error) {
	return r.store().ListAccounts(ctx)
}
func (r *PostgresRepository) AccountByID(ctx context.Context, id string) (*storedAccount, error) {
	return r.store().AccountByID(ctx, id)
}
func (r *PostgresRepository) AccountByUsername(ctx context.Context, username string) (*storedAccount, error) {
	return r.store().AccountByUsername(ctx, username)
}
func (r *PostgresRepository) SessionAccount(ctx context.Context, hash string, now time.Time) (*storedAccount, error) {
	return r.store().SessionAccount(ctx, hash, now)
}
func (r *PostgresRepository) EnabledAdminCountExcluding(ctx context.Context, id string) (int64, error) {
	return r.store().EnabledAdminCountExcluding(ctx, id)
}

type postgresStore struct{ queries *accountdb.Queries }

func (s *postgresStore) CountAccounts(ctx context.Context) (int64, error) {
	return s.queries.CountAccounts(ctx)
}

func (s *postgresStore) ListAccounts(ctx context.Context) ([]storedAccount, error) {
	rows, err := s.queries.ListAccounts(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]storedAccount, 0, len(rows))
	for _, row := range rows {
		result = append(result, storedFromFields(row.ID, row.Username, row.DisplayName, row.PasswordHash,
			row.Role, row.Enabled, row.CreatedAt, row.UpdatedAt, row.McpIds))
	}
	return result, nil
}

func (s *postgresStore) AccountByID(ctx context.Context, id string) (*storedAccount, error) {
	row, err := s.queries.GetAccountByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	account := storedFromFields(row.ID, row.Username, row.DisplayName, row.PasswordHash,
		row.Role, row.Enabled, row.CreatedAt, row.UpdatedAt, row.McpIds)
	return &account, nil
}

func (s *postgresStore) AccountByUsername(ctx context.Context, username string) (*storedAccount, error) {
	row, err := s.queries.GetAccountByUsername(ctx, username)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	account := storedFromFields(row.ID, row.Username, row.DisplayName, row.PasswordHash,
		row.Role, row.Enabled, row.CreatedAt, row.UpdatedAt, row.McpIds)
	return &account, nil
}

func (s *postgresStore) SessionAccount(ctx context.Context, hash string, now time.Time) (*storedAccount, error) {
	row, err := s.queries.GetSessionAccount(ctx, accountdb.GetSessionAccountParams{
		TokenHash: hash,
		ExpiresAt: timestamp(now),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	account := storedFromFields(row.ID, row.Username, row.DisplayName, row.PasswordHash,
		row.Role, row.Enabled, row.CreatedAt, row.UpdatedAt, row.McpIds)
	return &account, nil
}

func (s *postgresStore) EnabledAdminCountExcluding(ctx context.Context, id string) (int64, error) {
	return s.queries.CountEnabledAdminsExcluding(ctx, id)
}

func (s *postgresStore) InsertAccount(ctx context.Context, account storedAccount) error {
	err := s.queries.InsertAccount(ctx, accountdb.InsertAccountParams{
		ID: account.ID, Username: account.Username, DisplayName: account.DisplayName,
		PasswordHash: account.PasswordHash, Role: string(account.Role), Enabled: account.Enabled,
		CreatedAt: timestamp(account.CreatedAt), UpdatedAt: timestamp(account.UpdatedAt),
	})
	return translatePostgresError(err)
}

func (s *postgresStore) UpdateAccount(ctx context.Context, account storedAccount) error {
	err := s.queries.UpdateAccount(ctx, accountdb.UpdateAccountParams{
		ID: account.ID, Username: account.Username, DisplayName: account.DisplayName,
		PasswordHash: account.PasswordHash, Role: string(account.Role), Enabled: account.Enabled,
		UpdatedAt: timestamp(account.UpdatedAt),
	})
	return translatePostgresError(err)
}

func (s *postgresStore) DeleteAccount(ctx context.Context, id string) error {
	return s.queries.DeleteAccount(ctx, id)
}

func (s *postgresStore) ReplaceAccountMCPs(ctx context.Context, id string, ids []string) error {
	if err := s.queries.DeleteAccountMCPs(ctx, id); err != nil {
		return err
	}
	for _, mcpID := range ids {
		if err := s.queries.InsertAccountMCP(ctx, accountdb.InsertAccountMCPParams{AccountID: id, McpID: mcpID}); err != nil {
			return translatePostgresError(err)
		}
	}
	return nil
}

func (s *postgresStore) DeleteExpiredSessions(ctx context.Context, now time.Time) error {
	return s.queries.DeleteExpiredSessions(ctx, timestamp(now))
}

func (s *postgresStore) InsertSession(ctx context.Context, session storedSession) error {
	return translatePostgresError(s.queries.InsertSession(ctx, accountdb.InsertSessionParams{
		TokenHash: session.TokenHash, AccountID: session.AccountID,
		ExpiresAt: timestamp(session.ExpiresAt), CreatedAt: timestamp(session.CreatedAt),
	}))
}

func (s *postgresStore) DeleteSession(ctx context.Context, hash string) error {
	return s.queries.DeleteSession(ctx, hash)
}

func (s *postgresStore) DeleteAccountSessions(ctx context.Context, id string) error {
	return s.queries.DeleteAccountSessions(ctx, id)
}

func storedFromFields(id, username, displayName, passwordHash, role string, enabled bool,
	createdAt, updatedAt pgtype.Timestamptz, mcpIDs []string) storedAccount {
	return storedAccount{
		Account: Account{
			ID: id, Username: username, DisplayName: displayName, Role: Role(role), Enabled: enabled,
			MCPIDs: copyIDs(mcpIDs), CreatedAt: createdAt.Time, UpdatedAt: updatedAt.Time,
		},
		PasswordHash: passwordHash,
	}
}

func timestamp(value time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: value.UTC(), Valid: true}
}

func translatePostgresError(err error) error {
	if err == nil {
		return nil
	}
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) && pgError.Code == "23505" {
		return errRepositoryConflict
	}
	return err
}
