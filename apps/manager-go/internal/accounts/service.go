// Package accounts holds the platform's local accounts: bcrypt password hashes,
// roles, and the file- or PostgreSQL-backed repository the control API reads.
package accounts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

type Role string

const (
	RoleAdmin   Role = "admin"
	RoleProject Role = "project"
)

var (
	ErrInitialized    = errors.New("platform accounts are already initialized")
	ErrCredentials    = errors.New("invalid username or password")
	ErrNotFound       = errors.New("account not found")
	ErrUsername       = errors.New("username must contain 3-64 letters, numbers, dots, underscores or hyphens")
	ErrUsernameExists = errors.New("username already exists")
	ErrPassword       = errors.New("password must contain 8-72 characters")
	ErrRole           = errors.New("role must be admin or project")
	ErrMCPID          = errors.New("mcpIds contains an invalid MCP id")
	ErrLastAdmin      = errors.New("the last enabled administrator cannot be removed or disabled")
	usernamePattern   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{2,63}$`)
	mcpPattern        = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)
)

// copyIDs returns a non-nil copy of an account's MCP id list.
//
// The management API contract types mcpIds as a required array and the Console
// dereferences it directly (`account.mcpIds.join(", ")`), so an account with no
// grants has to marshal as [] rather than null. append([]string(nil), ids...) is
// not enough: appending zero elements onto a nil slice returns nil, which
// encoding/json renders as null and which blanks the Console render.
func copyIDs(ids []string) []string {
	out := make([]string, len(ids))
	copy(out, ids)
	return out
}

// Account is a Console management account. It is intentionally unrelated to
// contracts.UserContext, which represents the simulated or authenticated MCP
// caller handled by the Gateway.
type Account struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"displayName,omitempty"`
	Role        Role      `json:"role"`
	Enabled     bool      `json:"enabled"`
	MCPIDs      []string  `json:"mcpIds"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

func (a Account) IsAdmin() bool { return a.Role == RoleAdmin }

func (a Account) Allows(id string) bool {
	if a.IsAdmin() {
		return true
	}
	for _, allowed := range a.MCPIDs {
		if allowed == id {
			return true
		}
	}
	return false
}

type Service struct {
	repository Repository
	now        func() time.Time
}

func New(repository Repository) *Service {
	return &Service{repository: repository, now: time.Now}
}

func (s *Service) Load(ctx context.Context) error { return s.repository.Load(ctx) }

func (s *Service) Initialized(ctx context.Context) (bool, error) {
	count, err := s.repository.CountAccounts(ctx)
	return count > 0, err
}

type CreateInput struct {
	Username, DisplayName, Password string
	Role                            Role
	Enabled                         bool
	MCPIDs                          []string
}

type UpdateInput struct {
	Username, DisplayName, Password *string
	Role                            *Role
	Enabled                         *bool
	MCPIDs                          *[]string
}

func (s *Service) Setup(ctx context.Context, input CreateInput) (*Account, error) {
	// Cheap rejection before bcrypt; the transaction below still rechecks to
	// serialize competing first-admin requests.
	initialized, err := s.Initialized(ctx)
	if err != nil {
		return nil, err
	}
	if initialized {
		return nil, ErrInitialized
	}

	username, err := validUsername(input.Username)
	if err != nil {
		return nil, err
	}
	hash, err := passwordHash(input.Password)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	stored := storedAccount{
		Account: Account{
			ID: uuid.NewString(), Username: username, DisplayName: strings.TrimSpace(input.DisplayName),
			Role: RoleAdmin, Enabled: true, MCPIDs: []string{}, CreatedAt: now, UpdatedAt: now,
		},
		PasswordHash: hash,
	}
	err = s.repository.Transact(ctx, func(store Store) error {
		count, err := store.CountAccounts(ctx)
		if err != nil {
			return err
		}
		if count != 0 {
			return ErrInitialized
		}
		return store.InsertAccount(ctx, stored)
	})
	if errors.Is(err, errRepositoryConflict) {
		err = ErrInitialized
	}
	if err != nil {
		return nil, err
	}
	account := stored.Account
	return &account, nil
}

func (s *Service) List(ctx context.Context) ([]Account, error) {
	stored, err := s.repository.ListAccounts(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]Account, 0, len(stored))
	for _, account := range stored {
		result = append(result, account.Account)
	}
	return result, nil
}

func (s *Service) Create(ctx context.Context, input CreateInput) (*Account, error) {
	username, err := validUsername(input.Username)
	if err != nil {
		return nil, err
	}
	if input.Role != RoleAdmin && input.Role != RoleProject {
		return nil, ErrRole
	}
	hash, err := passwordHash(input.Password)
	if err != nil {
		return nil, err
	}
	ids, err := normalizeIDs(input.MCPIDs)
	if err != nil {
		return nil, err
	}
	if input.Role == RoleAdmin {
		ids = []string{}
	}
	now := s.now().UTC()
	stored := storedAccount{
		Account: Account{
			ID: uuid.NewString(), Username: username, DisplayName: strings.TrimSpace(input.DisplayName),
			Role: input.Role, Enabled: input.Enabled, MCPIDs: ids, CreatedAt: now, UpdatedAt: now,
		},
		PasswordHash: hash,
	}
	err = s.repository.Transact(ctx, func(store Store) error {
		if err := store.InsertAccount(ctx, stored); err != nil {
			return err
		}
		return store.ReplaceAccountMCPs(ctx, stored.ID, ids)
	})
	if errors.Is(err, errRepositoryConflict) {
		err = ErrUsernameExists
	}
	if err != nil {
		return nil, err
	}
	account := stored.Account
	return &account, nil
}

func (s *Service) Update(ctx context.Context, id string, input UpdateInput) (*Account, error) {
	var result Account
	err := s.repository.Transact(ctx, func(store Store) error {
		stored, err := store.AccountByID(ctx, id)
		if err != nil {
			return err
		}
		if stored == nil {
			return ErrNotFound
		}
		wasEnabledAdmin := stored.Role == RoleAdmin && stored.Enabled
		if input.Username != nil {
			stored.Username, err = validUsername(*input.Username)
			if err != nil {
				return err
			}
		}
		if input.DisplayName != nil {
			stored.DisplayName = strings.TrimSpace(*input.DisplayName)
		}
		if input.Role != nil {
			if *input.Role != RoleAdmin && *input.Role != RoleProject {
				return ErrRole
			}
			stored.Role = *input.Role
		}
		if input.Enabled != nil {
			stored.Enabled = *input.Enabled
		}
		if input.MCPIDs != nil {
			stored.MCPIDs, err = normalizeIDs(*input.MCPIDs)
			if err != nil {
				return err
			}
		}
		if stored.Role == RoleAdmin {
			stored.MCPIDs = []string{}
		}
		if wasEnabledAdmin && (stored.Role != RoleAdmin || !stored.Enabled) {
			count, err := store.EnabledAdminCountExcluding(ctx, id)
			if err != nil {
				return err
			}
			if count == 0 {
				return ErrLastAdmin
			}
		}
		passwordChanged := input.Password != nil
		if passwordChanged {
			stored.PasswordHash, err = passwordHash(*input.Password)
			if err != nil {
				return err
			}
		}
		stored.UpdatedAt = s.now().UTC()
		if err := store.UpdateAccount(ctx, *stored); err != nil {
			return err
		}
		if err := store.ReplaceAccountMCPs(ctx, id, stored.MCPIDs); err != nil {
			return err
		}
		if passwordChanged || !stored.Enabled {
			if err := store.DeleteAccountSessions(ctx, id); err != nil {
				return err
			}
		}
		result = stored.Account
		return nil
	})
	if errors.Is(err, errRepositoryConflict) {
		err = ErrUsernameExists
	}
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func (s *Service) Delete(ctx context.Context, id string) error {
	return s.repository.Transact(ctx, func(store Store) error {
		stored, err := store.AccountByID(ctx, id)
		if err != nil {
			return err
		}
		if stored == nil {
			return ErrNotFound
		}
		if stored.Role == RoleAdmin && stored.Enabled {
			count, err := store.EnabledAdminCountExcluding(ctx, id)
			if err != nil {
				return err
			}
			if count == 0 {
				return ErrLastAdmin
			}
		}
		return store.DeleteAccount(ctx, id)
	})
}

func (s *Service) Login(ctx context.Context, username, password string) (*Account, string, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	stored, err := s.repository.AccountByUsername(ctx, username)
	if err != nil {
		return nil, "", err
	}
	if stored == nil || !stored.Enabled || bcrypt.CompareHashAndPassword([]byte(stored.PasswordHash), []byte(password)) != nil {
		return nil, "", ErrCredentials
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.now().UTC()
	var account Account
	err = s.repository.Transact(ctx, func(store Store) error {
		current, err := store.AccountByUsername(ctx, username)
		if err != nil {
			return err
		}
		// Recheck after the password comparison: an administrator may have
		// disabled the account or changed its password in the meantime.
		if current == nil || !current.Enabled || current.ID != stored.ID || current.PasswordHash != stored.PasswordHash {
			return ErrCredentials
		}
		if err := store.DeleteExpiredSessions(ctx, now); err != nil {
			return err
		}
		if err := store.InsertSession(ctx, storedSession{
			TokenHash: tokenHash(token), AccountID: current.ID,
			ExpiresAt: now.Add(8 * time.Hour), CreatedAt: now,
		}); err != nil {
			return err
		}
		account = current.Account
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	return &account, token, nil
}

func (s *Service) Authenticate(ctx context.Context, token string) (*Account, error) {
	stored, err := s.repository.SessionAccount(ctx, tokenHash(token), s.now().UTC())
	if err != nil {
		return nil, err
	}
	if stored == nil || !stored.Enabled {
		return nil, nil
	}
	account := stored.Account
	return &account, nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	return s.repository.Transact(ctx, func(store Store) error {
		return store.DeleteSession(ctx, tokenHash(token))
	})
}

func validUsername(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if !usernamePattern.MatchString(value) {
		return "", ErrUsername
	}
	return value, nil
}

func passwordHash(value string) (string, error) {
	if len(value) < 8 || len(value) > 72 {
		return "", ErrPassword
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(value), bcrypt.DefaultCost)
	return string(hash), err
}

func normalizeIDs(values []string) ([]string, error) {
	seen := map[string]bool{}
	result := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if !mcpPattern.MatchString(value) {
			return nil, ErrMCPID
		}
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	sort.Strings(result)
	return result, nil
}

func tokenHash(value string) string {
	hash := sha256.Sum256([]byte(value))
	return hex.EncodeToString(hash[:])
}
