package catalog

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

// catalogDocumentVersion is the schema version of the persisted catalog.
const catalogDocumentVersion = 1

// CatalogDocument is the persisted catalog: one entry per repository plus the
// MCP directories discovered in each checkout.
type CatalogDocument struct {
	Version      int                                 `json:"version"`
	Repositories map[string]contracts.RepositorySpec `json:"repositories"`
	// Checkouts holds the synchronized state for each repository. Its JSON name
	// is part of the persisted catalog contract.
	Checkouts map[string]CatalogEntry `json:"checkouts"`
}

// UnmarshalJSON also accepts the legacy `entries` collection.
//
// Earlier Go builds wrote the collection as `entries`. Reading that key when
// `checkouts` is absent prevents an upgrade from silently hiding repositories.
func (d *CatalogDocument) UnmarshalJSON(data []byte) error {
	var raw struct {
		Version      int                                 `json:"version"`
		Repositories map[string]contracts.RepositorySpec `json:"repositories"`
		Checkouts    map[string]CatalogEntry             `json:"checkouts"`
		Entries      map[string]CatalogEntry             `json:"entries"`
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

// CatalogEntry is one repository plus its checkout and scanned MCPs.
//
// Error is set when the last sync failed; a failed entry keeps its checkout
// directory but carries no scanned MCPs, so one broken repository never blocks
// a catalog sync.
type CatalogEntry struct {
	Spec     contracts.RepositorySpec        `json:"spec"`
	Checkout *contracts.RepositoryCheckout   `json:"checkout,omitempty"`
	Mcps     map[string]contracts.CatalogMcp `json:"mcps,omitempty"`
	Error    string                          `json:"error,omitempty"`
}

// NewCatalogDocument returns an empty catalog document.
func NewCatalogDocument() CatalogDocument {
	return CatalogDocument{
		Version:      catalogDocumentVersion,
		Repositories: map[string]contracts.RepositorySpec{},
		Checkouts:    map[string]CatalogEntry{},
	}
}

// NormalizeCatalogDocument fills in the collections of a partially decoded
// catalog document and pins its schema version.
func NormalizeCatalogDocument(document CatalogDocument) CatalogDocument {
	if document.Repositories == nil {
		document.Repositories = map[string]contracts.RepositorySpec{}
	}
	if document.Checkouts == nil {
		document.Checkouts = map[string]CatalogEntry{}
	}
	document.Version = catalogDocumentVersion
	return document
}

// document loads and normalizes the persisted catalog.
func (s *Service) document(ctx context.Context) (CatalogDocument, error) {
	if s.store == nil {
		return CatalogDocument{}, errors.New("catalog: no state store configured")
	}
	document, err := s.store.Load(ctx)
	if err != nil {
		return CatalogDocument{}, err
	}
	return NormalizeCatalogDocument(document), nil
}

// mutate loads the catalog and applies one mutation under the store lock.
func (s *Service) mutate(ctx context.Context, mutator func(*CatalogDocument) error) (CatalogDocument, error) {
	if s.store == nil {
		return CatalogDocument{}, errors.New("catalog: no state store configured")
	}
	if err := database.EnsureLoaded(ctx, s.store); err != nil {
		return CatalogDocument{}, err
	}
	document, err := s.store.Mutate(ctx, func(document *CatalogDocument) error {
		*document = NormalizeCatalogDocument(*document)
		return mutator(document)
	})
	if err != nil {
		return CatalogDocument{}, err
	}
	return NormalizeCatalogDocument(document), nil
}
