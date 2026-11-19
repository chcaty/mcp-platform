package catalog

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/skill"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

// catalogDocumentVersion is the schema version of the persisted catalog.
const catalogDocumentVersion = 1

// Document is the persisted catalog: one entry per repository plus the
// MCP directories discovered in each checkout.
type Document struct {
	Version      int                                 `json:"version"`
	Repositories map[string]contracts.RepositorySpec `json:"repositories"`
	// Checkouts holds the synchronized state for each repository. Its JSON name
	// is part of the persisted catalog contract.
	Checkouts map[string]Entry `json:"checkouts"`
}

// UnmarshalJSON also accepts the legacy `entries` collection.
//
// Earlier Go builds wrote the collection as `entries`. Reading that key when
// `checkouts` is absent prevents an upgrade from silently hiding repositories.
func (d *Document) UnmarshalJSON(data []byte) error {
	var raw struct {
		Version      int                                 `json:"version"`
		Repositories map[string]contracts.RepositorySpec `json:"repositories"`
		Checkouts    map[string]Entry                    `json:"checkouts"`
		Entries      map[string]Entry                    `json:"entries"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	d.Version = raw.Version
	d.Repositories = raw.Repositories
	d.Checkouts = raw.Checkouts
	if d.Checkouts == nil {
		d.Checkouts = raw.Entries
	}
	return nil
}

// Entry is one repository plus its checkout and scanned MCPs.
//
// Error is set when the last sync failed. If the repository definition is
// unchanged, the last successful checkout and scanned MCPs remain available.
type Entry struct {
	Spec     contracts.RepositorySpec        `json:"spec"`
	Checkout *contracts.RepositoryCheckout   `json:"checkout,omitempty"`
	Mcps     map[string]contracts.CatalogMcp `json:"mcps,omitempty"`
	Skills   []skill.Record                  `json:"skills,omitempty"`
	Error    string                          `json:"error,omitempty"`
}

// DefaultDocument returns an empty catalog document.
func DefaultDocument() Document {
	return Document{
		Version:      catalogDocumentVersion,
		Repositories: map[string]contracts.RepositorySpec{},
		Checkouts:    map[string]Entry{},
	}
}

// NormalizeDocument fills in the collections of a partially decoded
// catalog document and pins its schema version.
func NormalizeDocument(document Document) Document {
	if document.Repositories == nil {
		document.Repositories = map[string]contracts.RepositorySpec{}
	}
	if document.Checkouts == nil {
		document.Checkouts = map[string]Entry{}
	}
	document.Version = catalogDocumentVersion
	return document
}

// document loads and normalizes the persisted catalog.
func (s *Service) document(ctx context.Context) (Document, error) {
	if s.store == nil {
		return Document{}, errors.New("catalog: no state store configured")
	}
	document, err := s.store.Load(ctx)
	if err != nil {
		return Document{}, err
	}
	return NormalizeDocument(document), nil
}

// mutate loads the catalog and applies one mutation under the store lock.
func (s *Service) mutate(ctx context.Context, mutator func(*Document) error) (Document, error) {
	if s.store == nil {
		return Document{}, errors.New("catalog: no state store configured")
	}
	if err := statestore.EnsureLoaded(ctx, s.store); err != nil {
		return Document{}, err
	}
	document, err := s.store.Mutate(ctx, func(document *Document) error {
		*document = NormalizeDocument(*document)
		return mutator(document)
	})
	if err != nil {
		return Document{}, err
	}
	return NormalizeDocument(document), nil
}
