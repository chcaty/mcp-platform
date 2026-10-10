package accounts

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type fileDocument struct {
	Version  int                      `json:"version"`
	Accounts map[string]storedAccount `json:"accounts"`
	Sessions map[string]storedSession `json:"sessions"`
}

// legacyFileDocument is the short-lived v1 shape used before accounts were
// split from the generic TS-style state document. Keeping this decoder avoids
// silently presenting an empty login screen to a local installation that
// already initialized an administrator during that transition.
type legacyFileDocument struct {
	Version int                    `json:"version"`
	Entries map[string]legacyEntry `json:"entries"`
}

type legacyEntry struct {
	Account *storedAccount `json:"account,omitempty"`
	Session *struct {
		AccountID string    `json:"accountId"`
		ExpiresAt time.Time `json:"expiresAt"`
	} `json:"session,omitempty"`
}

func newFileDocument() fileDocument {
	return fileDocument{Version: 2, Accounts: map[string]storedAccount{}, Sessions: map[string]storedSession{}}
}

// FileRepository is the local-mode account repository. A transaction mutates
// a private snapshot and atomically replaces the JSON file only after the
// callback succeeds.
type FileRepository struct {
	mu     sync.RWMutex
	path   string
	loaded bool
	state  fileDocument
}

func NewFileRepository(path string) *FileRepository {
	return &FileRepository{path: path, state: newFileDocument()}
}

func (r *FileRepository) Load(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.loaded {
		return nil
	}
	if r.path == "" {
		r.loaded = true
		return nil
	}
	data, err := os.ReadFile(r.path)
	if err != nil {
		if os.IsNotExist(err) {
			r.loaded = true
			return nil
		}
		return fmt.Errorf("read management accounts: %w", err)
	}
	var state fileDocument
	if err := json.Unmarshal(data, &state); err != nil {
		return fmt.Errorf("decode management accounts: %w", err)
	}
	if state.Version < 2 {
		migrated, err := migrateLegacyFile(data)
		if err != nil {
			return fmt.Errorf("migrate management accounts: %w", err)
		}
		state = migrated
	}
	if state.Accounts == nil {
		state.Accounts = map[string]storedAccount{}
	}
	if state.Sessions == nil {
		state.Sessions = map[string]storedSession{}
	}
	state.Version = 2
	r.state, r.loaded = state, true
	return nil
}

func migrateLegacyFile(data []byte) (fileDocument, error) {
	var legacy legacyFileDocument
	if err := json.Unmarshal(data, &legacy); err != nil {
		return fileDocument{}, err
	}
	migrated := newFileDocument()
	for key, entry := range legacy.Entries {
		if entry.Account != nil {
			account := *entry.Account
			account.MCPIDs = copyIDs(account.MCPIDs)
			migrated.Accounts[account.ID] = account
		}
		if entry.Session != nil {
			hash := strings.TrimPrefix(key, "session:")
			migrated.Sessions[hash] = storedSession{
				TokenHash: hash, AccountID: entry.Session.AccountID,
				ExpiresAt: entry.Session.ExpiresAt,
			}
		}
	}
	return migrated, nil
}

func (r *FileRepository) Transact(ctx context.Context, operation func(Store) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loaded {
		return errRepositoryNotLoaded
	}
	working := cloneFileDocument(r.state)
	store := &fileStore{state: &working}
	if err := operation(store); err != nil {
		return err
	}
	if err := r.persist(working); err != nil {
		return err
	}
	r.state = working
	return nil
}

func (r *FileRepository) persist(state fileDocument) error {
	if r.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temporary := fmt.Sprintf("%s.%d.tmp", r.path, os.Getpid())
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(temporary, r.path); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return nil
}

func cloneFileDocument(source fileDocument) fileDocument {
	target := newFileDocument()
	for id, account := range source.Accounts {
		account.MCPIDs = copyIDs(account.MCPIDs)
		target.Accounts[id] = account
	}
	for hash, session := range source.Sessions {
		target.Sessions[hash] = session
	}
	return target
}

// readFileValue holds the repository read lock while a typed query runs.
func readFileValue[T any](r *FileRepository, operation func(*fileStore) (T, error)) (T, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.loaded {
		var zero T
		return zero, errRepositoryNotLoaded
	}
	return operation(&fileStore{state: &r.state})
}

func (r *FileRepository) CountAccounts(ctx context.Context) (int64, error) {
	return readFileValue(r, func(s *fileStore) (int64, error) { return s.CountAccounts(ctx) })
}
func (r *FileRepository) ListAccounts(ctx context.Context) ([]storedAccount, error) {
	return readFileValue(r, func(s *fileStore) ([]storedAccount, error) { return s.ListAccounts(ctx) })
}
func (r *FileRepository) AccountByID(ctx context.Context, id string) (*storedAccount, error) {
	return readFileValue(r, func(s *fileStore) (*storedAccount, error) { return s.AccountByID(ctx, id) })
}
func (r *FileRepository) AccountByUsername(ctx context.Context, username string) (*storedAccount, error) {
	return readFileValue(r, func(s *fileStore) (*storedAccount, error) { return s.AccountByUsername(ctx, username) })
}
func (r *FileRepository) SessionAccount(ctx context.Context, hash string, now time.Time) (*storedAccount, error) {
	return readFileValue(r, func(s *fileStore) (*storedAccount, error) { return s.SessionAccount(ctx, hash, now) })
}
func (r *FileRepository) EnabledAdminCountExcluding(ctx context.Context, id string) (int64, error) {
	return readFileValue(r, func(s *fileStore) (int64, error) { return s.EnabledAdminCountExcluding(ctx, id) })
}

type fileStore struct{ state *fileDocument }

func (s *fileStore) CountAccounts(context.Context) (int64, error) {
	return int64(len(s.state.Accounts)), nil
}
func (s *fileStore) ListAccounts(context.Context) ([]storedAccount, error) {
	result := make([]storedAccount, 0, len(s.state.Accounts))
	for _, account := range s.state.Accounts {
		account.MCPIDs = copyIDs(account.MCPIDs)
		result = append(result, account)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Username < result[j].Username })
	return result, nil
}
func (s *fileStore) AccountByID(_ context.Context, id string) (*storedAccount, error) {
	account, ok := s.state.Accounts[id]
	if !ok {
		return nil, nil
	}
	account.MCPIDs = copyIDs(account.MCPIDs)
	return &account, nil
}
func (s *fileStore) AccountByUsername(_ context.Context, username string) (*storedAccount, error) {
	for _, account := range s.state.Accounts {
		if account.Username == username {
			account.MCPIDs = copyIDs(account.MCPIDs)
			return &account, nil
		}
	}
	return nil, nil
}
func (s *fileStore) SessionAccount(_ context.Context, hash string, now time.Time) (*storedAccount, error) {
	session, ok := s.state.Sessions[hash]
	if !ok || !session.ExpiresAt.After(now) {
		return nil, nil
	}
	return s.AccountByID(context.Background(), session.AccountID)
}
func (s *fileStore) EnabledAdminCountExcluding(_ context.Context, id string) (int64, error) {
	var count int64
	for _, account := range s.state.Accounts {
		if account.ID != id && account.Role == RoleAdmin && account.Enabled {
			count++
		}
	}
	return count, nil
}
func (s *fileStore) InsertAccount(_ context.Context, account storedAccount) error {
	for _, current := range s.state.Accounts {
		if current.Username == account.Username {
			return errRepositoryConflict
		}
	}
	s.state.Accounts[account.ID] = account
	return nil
}
func (s *fileStore) UpdateAccount(_ context.Context, account storedAccount) error {
	if _, ok := s.state.Accounts[account.ID]; !ok {
		return ErrNotFound
	}
	for id, current := range s.state.Accounts {
		if id != account.ID && current.Username == account.Username {
			return errRepositoryConflict
		}
	}
	s.state.Accounts[account.ID] = account
	return nil
}
func (s *fileStore) DeleteAccount(_ context.Context, id string) error {
	delete(s.state.Accounts, id)
	return s.DeleteAccountSessions(context.Background(), id)
}
func (s *fileStore) ReplaceAccountMCPs(_ context.Context, id string, ids []string) error {
	account := s.state.Accounts[id]
	account.MCPIDs = copyIDs(ids)
	s.state.Accounts[id] = account
	return nil
}
func (s *fileStore) DeleteExpiredSessions(_ context.Context, now time.Time) error {
	for hash, session := range s.state.Sessions {
		if !session.ExpiresAt.After(now) {
			delete(s.state.Sessions, hash)
		}
	}
	return nil
}
func (s *fileStore) InsertSession(_ context.Context, session storedSession) error {
	s.state.Sessions[session.TokenHash] = session
	return nil
}
func (s *fileStore) DeleteSession(_ context.Context, hash string) error {
	delete(s.state.Sessions, hash)
	return nil
}
func (s *fileStore) DeleteAccountSessions(_ context.Context, id string) error {
	for hash, session := range s.state.Sessions {
		if session.AccountID == id {
			delete(s.state.Sessions, hash)
		}
	}
	return nil
}
