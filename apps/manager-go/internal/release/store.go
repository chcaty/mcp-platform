// Package release retains published MCP artifacts and their withdrawal state.
// It reuses existing builds and deployments; it does not execute either.
package release

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/jsonvalue"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

var (
	ErrValidation  = errors.New("invalid release")
	ErrConflict    = errors.New("release version or revision conflicts")
	ErrNotFound    = errors.New("release not found")
	ErrWithdrawn   = errors.New("release has been withdrawn")
	ErrUnavailable = errors.New("release store is unavailable")
)

// Record retains the private execution manifest alongside public evidence.
// Only the embedded MarketRelease may be returned by HTTP or MCP read APIs.
type Record struct {
	contracts.MarketRelease
	Manifest *contracts.CatalogMcp `json:"manifest"`
}

type Document struct {
	Version  int               `json:"version"`
	Versions map[string]Record `json:"versions"`
}

func CreateDefault() Document { return Document{Version: 1, Versions: map[string]Record{}} }

func NormalizeDocument(document Document) Document {
	if document.Versions == nil {
		document.Versions = map[string]Record{}
	}
	document.Version = 1
	return document
}

type Store struct {
	store     statestore.Store[Document]
	now       func() time.Time
	loadMu    sync.Mutex
	validated bool
}

func New(store statestore.Store[Document]) *Store { return &Store{store: store, now: time.Now} }

// Load fails closed on corrupt evidence. It never synthesizes an empty release
// history after a read failure or repairs the identity of persisted records.
func (s *Store) Load(ctx context.Context) error {
	if s == nil || s.store == nil {
		return ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.loadMu.Lock()
	defer s.loadMu.Unlock()
	if s.validated {
		return nil
	}
	document, err := s.store.Load(ctx)
	if err != nil {
		return err
	}
	for id, record := range document.Versions {
		if err := validateStored(id, record); err != nil {
			return fmt.Errorf("%w: persisted release evidence is invalid", ErrValidation)
		}
	}
	s.validated = true
	return nil
}

func (s *Store) ListAll(ctx context.Context) ([]contracts.MarketRelease, error) {
	if err := s.Load(ctx); err != nil {
		return nil, err
	}
	items, err := statestore.ReadProjection(ctx, s.store, func(document Document) []contracts.MarketRelease {
		items := make([]contracts.MarketRelease, 0, len(document.Versions))
		for _, record := range document.Versions {
			items = append(items, publicRecord(record))
		}
		return items
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].PublishedAt != items[j].PublishedAt {
			return items[i].PublishedAt > items[j].PublishedAt
		}
		return items[i].ID < items[j].ID
	})
	return items, nil
}

func (s *Store) List(ctx context.Context, entryID string) ([]contracts.MarketRelease, error) {
	items, err := s.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	filtered := make([]contracts.MarketRelease, 0, len(items))
	for _, item := range items {
		if item.EntryID == entryID {
			filtered = append(filtered, item)
		}
	}
	return filtered, nil
}

// GetRecord is for trusted deployment execution. Never serialize it directly.
func (s *Store) GetRecord(ctx context.Context, entryID, id string) (*Record, error) {
	if err := s.Load(ctx); err != nil {
		return nil, err
	}
	return statestore.ReadProjection(ctx, s.store, func(document Document) *Record {
		record, ok := document.Versions[id]
		if !ok || record.EntryID != entryID {
			return nil
		}
		return &record
	})
}

func (s *Store) Get(ctx context.Context, entryID, id string) (*contracts.MarketRelease, error) {
	record, err := s.GetRecord(ctx, entryID, id)
	if err != nil || record == nil {
		return nil, err
	}
	result := publicRecord(*record)
	return &result, nil
}

func (s *Store) ResolvePublished(ctx context.Context, entryID, id string) (*Record, error) {
	record, err := s.GetRecord(ctx, entryID, id)
	if err != nil {
		return nil, err
	}
	if record == nil {
		return nil, ErrNotFound
	}
	if record.Status != contracts.MarketReleasePublished {
		return nil, ErrWithdrawn
	}
	return record, nil
}

// Publish freezes evidence and atomically reserves the source/version pair.
// A withdrawn version remains reserved and can never be rebound to an image.
func (s *Store) Publish(ctx context.Context, record Record) (*contracts.MarketRelease, error) {
	if err := s.Load(ctx); err != nil {
		return nil, err
	}
	prepared, err := prepareRecord(record, s.now().UTC())
	if err != nil {
		return nil, err
	}
	saved, err := statestore.MutateEntity(ctx, s.store, "Versions", prepared.ID, func(existing *Record) (*Record, error) {
		if existing != nil {
			return nil, ErrConflict
		}
		return &prepared, nil
	})
	if err != nil {
		return nil, err
	}
	result := publicRecord(*saved)
	return &result, nil
}

// Withdraw changes only lifecycle fields. The revision comparison happens
// inside the same serialized mutation as the durable write on both backends.
func (s *Store) Withdraw(ctx context.Context, entryID, id string, expectedRevision int, reason string) (*contracts.MarketRelease, error) {
	if err := s.Load(ctx); err != nil {
		return nil, err
	}
	if expectedRevision < 1 {
		return nil, fmt.Errorf("%w: expectedRevision must be positive", ErrValidation)
	}
	reason, err := releaseText(reason, "withdrawReason", 1000, true)
	if err != nil {
		return nil, err
	}
	if reason == "" {
		return nil, fmt.Errorf("%w: withdrawal reason is required", ErrValidation)
	}
	withdrawnAt := timestamp(s.now().UTC())
	saved, err := statestore.MutateEntity(ctx, s.store, "Versions", id, func(existing *Record) (*Record, error) {
		if existing == nil || existing.EntryID != entryID {
			return nil, ErrNotFound
		}
		if existing.Revision != expectedRevision {
			return nil, ErrConflict
		}
		if existing.Status != contracts.MarketReleasePublished {
			return nil, ErrWithdrawn
		}
		existing.Status = contracts.MarketReleaseWithdrawn
		existing.Revision++
		existing.WithdrawnAt = withdrawnAt
		existing.WithdrawReason = reason
		return existing, nil
	})
	if err != nil {
		return nil, err
	}
	result := publicRecord(*saved)
	return &result, nil
}

func publicRecord(record Record) contracts.MarketRelease {
	result := record.MarketRelease
	result.Metadata = contracts.CloneMCPMetadata(result.Metadata)
	result.Quality.Checks = append([]contracts.MarketReleaseCheck{}, record.Quality.Checks...)
	return result
}

func cloneRecord(record Record) (Record, error) { return jsonvalue.Clone(record) }

func timestamp(at time.Time) string { return at.Format("2006-01-02T15:04:05.000Z") }
