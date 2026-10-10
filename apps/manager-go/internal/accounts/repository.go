package accounts

import (
	"context"
	"errors"
	"time"
)

var (
	errRepositoryConflict  = errors.New("account repository conflict")
	errRepositoryNotLoaded = errors.New("accounts repository must be loaded before use")
)

// storedAccount is the persistence model. Password material never appears in
// the public Account returned by the service or encoded by the HTTP layer.
type storedAccount struct {
	Account
	PasswordHash string `json:"passwordHash"`
}

type storedSession struct {
	TokenHash string    `json:"tokenHash"`
	AccountID string    `json:"accountId"`
	ExpiresAt time.Time `json:"expiresAt"`
	CreatedAt time.Time `json:"createdAt"`
}

// Reader contains the queries that are safe outside a transaction.
type Reader interface {
	CountAccounts(context.Context) (int64, error)
	ListAccounts(context.Context) ([]storedAccount, error)
	AccountByID(context.Context, string) (*storedAccount, error)
	AccountByUsername(context.Context, string) (*storedAccount, error)
	SessionAccount(context.Context, string, time.Time) (*storedAccount, error)
	EnabledAdminCountExcluding(context.Context, string) (int64, error)
}

// Store is available only inside Repository.Transact. Keeping mutations out
// of Repository prevents callers from accidentally splitting a business
// operation across several PostgreSQL transactions or file writes.
type Store interface {
	Reader
	InsertAccount(context.Context, storedAccount) error
	UpdateAccount(context.Context, storedAccount) error
	DeleteAccount(context.Context, string) error
	ReplaceAccountMCPs(context.Context, string, []string) error
	DeleteExpiredSessions(context.Context, time.Time) error
	InsertSession(context.Context, storedSession) error
	DeleteSession(context.Context, string) error
	DeleteAccountSessions(context.Context, string) error
}

// Repository owns persistence lifecycle and transaction boundaries. Business
// rules stay in Service and run once against either backend through Transact.
type Repository interface {
	Reader
	Load(context.Context) error
	Transact(context.Context, func(Store) error) error
}
