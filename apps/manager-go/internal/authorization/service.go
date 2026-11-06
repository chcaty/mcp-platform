// Package authorization issues scoped credentials for model clients of the
// Manager MCP endpoint. These grants do not control Console access or runtimes.
package authorization

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

const (
	PermissionDeploy  = "deploy"
	PermissionPublish = "publish"
)

var (
	ErrValidation  = errors.New("invalid authorization code settings")
	ErrNotFound    = errors.New("authorization code not found")
	ErrUnavailable = errors.New("authorization code store is unavailable")
)

// Record is the public metadata of an authorization code. A raw code and its
// hash are deliberately absent from every Console list and mutation response.
type Record struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	MCPIDs      []string   `json:"mcpIds"`
	Permissions []string   `json:"permissions"`
	Enabled     bool       `json:"enabled"`
	CreatedAt   time.Time  `json:"createdAt"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
}

// Grant carries the explicit scope of a currently valid code. Executors must
// resolve existing deployment and source identities before checking this scope.
type Grant struct{ Record }

// ActiveAt reports whether the code is enabled, in scope and still in date.
func (g *Grant) ActiveAt(now time.Time) bool {
	return g != nil && g.Enabled && len(g.MCPIDs) > 0 && (g.ExpiresAt == nil || g.ExpiresAt.After(now))
}

// AllowsMCP compares complete identifiers; no prefix or wildcard grants exist.
func (g Grant) AllowsMCP(id string) bool {
	return validMCPID(id) && slices.Contains(g.MCPIDs, id)
}

// AllowsPermission accepts only a supported, explicitly assigned permission.
func (g Grant) AllowsPermission(permission string) bool {
	if permission != PermissionDeploy && permission != PermissionPublish {
		return false
	}
	return slices.Contains(g.Permissions, permission)
}

func (g Grant) Allows(mcpID, permission string) bool {
	return g.AllowsMCP(mcpID) && g.AllowsPermission(permission)
}

// StoredCode is an internal persistence entry. It must never be returned by an
// HTTP or MCP handler. CodeHash is SHA-256 of the random credential.
type StoredCode struct {
	Record
	CodeHash string `json:"codeHash"`
}

// Document stores codes by their public record ID, matching document entity
// tables. Only hashes persist; a lost raw code must be replaced with a new one.
type Document struct {
	Version int                   `json:"version"`
	Codes   map[string]StoredCode `json:"codes"`
}

func CreateDefault() Document {
	return Document{Version: 1, Codes: map[string]StoredCode{}}
}

func NormalizeDocument(value Document) Document {
	if value.Codes == nil {
		value.Codes = map[string]StoredCode{}
	}
	value.Version = 1
	return value
}

type CreateInput struct {
	Name        string
	MCPIDs      []string
	Permissions []string
	ExpiresAt   *time.Time
}

type Service struct {
	store statestore.Store[Document]
	now   func() time.Time
}

func New(store statestore.Store[Document]) *Service {
	return &Service{store: store, now: time.Now}
}

func (s *Service) Load(ctx context.Context) error {
	if s == nil || s.store == nil {
		return ErrUnavailable
	}
	return statestore.EnsureLoaded(ctx, s.store)
}

func (s *Service) List(ctx context.Context) ([]Record, error) {
	if err := s.Load(ctx); err != nil {
		return nil, err
	}
	records, err := statestore.ReadProjection(ctx, s.store, func(document Document) []Record {
		records := make([]Record, 0, len(document.Codes))
		for _, stored := range document.Codes {
			records = append(records, stored.Record)
		}
		return records
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(records, func(i, j int) bool {
		if !records[i].CreatedAt.Equal(records[j].CreatedAt) {
			return records[i].CreatedAt.After(records[j].CreatedAt)
		}
		return records[i].ID < records[j].ID
	})
	return records, nil
}

// Create returns the raw credential exactly once, after its hash was saved.
// The returned record contains no secret and may be shown in the Console.
func (s *Service) Create(ctx context.Context, input CreateInput) (*Record, string, error) {
	if err := s.Load(ctx); err != nil {
		return nil, "", err
	}
	now := s.now().UTC()
	input, err := normalizeInput(input, now)
	if err != nil {
		return nil, "", err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, "", fmt.Errorf("generate authorization code: %w", err)
	}
	code := base64.RawURLEncoding.EncodeToString(raw)
	entry := StoredCode{
		Record: Record{
			ID: uuid.NewString(), Name: input.Name, MCPIDs: input.MCPIDs,
			Permissions: input.Permissions, Enabled: true, CreatedAt: now, ExpiresAt: input.ExpiresAt,
		},
		CodeHash: hashCode(code),
	}
	if _, err := s.store.Mutate(ctx, func(document *Document) error {
		if document.Codes == nil {
			document.Codes = map[string]StoredCode{}
		}
		if _, exists := document.Codes[entry.ID]; exists {
			return errors.New("authorization code identifier already exists")
		}
		document.Codes[entry.ID] = entry
		return nil
	}); err != nil {
		return nil, "", err
	}
	record := cloneRecord(entry.Record)
	return &record, code, nil
}

func (s *Service) SetEnabled(ctx context.Context, id string, enabled bool) (*Record, error) {
	if err := s.Load(ctx); err != nil {
		return nil, err
	}
	document, err := s.store.Mutate(ctx, func(document *Document) error {
		stored, ok := document.Codes[id]
		if !ok {
			return ErrNotFound
		}
		stored.Enabled = enabled
		document.Codes[id] = stored
		return nil
	})
	if err != nil {
		return nil, err
	}
	record := cloneRecord(document.Codes[id].Record)
	return &record, nil
}

func (s *Service) Delete(ctx context.Context, id string) error {
	if err := s.Load(ctx); err != nil {
		return err
	}
	_, err := s.store.Mutate(ctx, func(document *Document) error {
		if _, ok := document.Codes[id]; !ok {
			return ErrNotFound
		}
		delete(document.Codes, id)
		return nil
	})
	return err
}

// Authenticate checks current metadata for every request. It issues no login
// session and caches no grant, so disabling/deleting a code takes effect on the
// next MCP request. Invalid, disabled and expired credentials all return nil.
func (s *Service) Authenticate(ctx context.Context, code string) (*Grant, error) {
	if err := s.Load(ctx); err != nil {
		return nil, err
	}
	if len(code) != base64.RawURLEncoding.EncodedLen(32) {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(code)
	if err != nil || len(raw) != 32 {
		return nil, nil
	}
	wanted := hashCode(code)
	now := s.now().UTC()
	return statestore.ReadProjection(ctx, s.store, func(document Document) *Grant {
		for id, stored := range document.Codes {
			if subtle.ConstantTimeCompare([]byte(stored.CodeHash), []byte(wanted)) != 1 {
				continue
			}
			grant := &Grant{Record: stored.Record}
			if stored.ID != id || !grant.ActiveAt(now) {
				return nil
			}
			// Reject malformed persisted scope rather than granting partially
			// valid privileges if state was edited outside the Console.
			if !validStoredScope(stored.Record) {
				return nil
			}
			return grant
		}
		return nil
	})
}

func hashCode(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

func cloneRecord(record Record) Record {
	record.MCPIDs = append([]string{}, record.MCPIDs...)
	record.Permissions = append([]string{}, record.Permissions...)
	if record.ExpiresAt != nil {
		expires := *record.ExpiresAt
		record.ExpiresAt = &expires
	}
	return record
}
