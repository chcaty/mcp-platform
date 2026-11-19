package catalog

import (
	"context"
	"path/filepath"
	"sort"

	"github.com/mcp-platform/contracts"
)

// List returns the API view of every registered repository, sorted by id.
func (s *Service) List(ctx context.Context) ([]contracts.CatalogEntryView, error) {
	document, err := s.document(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]contracts.CatalogEntryView, 0, len(document.Repositories))
	for _, spec := range document.Repositories {
		views = append(views, s.view(document, spec))
	}
	sort.Slice(views, func(left, right int) bool { return views[left].Spec.ID < views[right].Spec.ID })
	return views, nil
}

// Entries returns every registered repository together with its scanned MCPs,
// sorted by repository id so a caller that builds a projection from them does so
// in a deterministic order.
//
// It exists because the API view (List) deliberately omits the scanned MCPs: the
// service catalog needs "which services does this repository declare", which the
// view cannot answer.
func (s *Service) Entries(ctx context.Context) ([]Entry, error) {
	document, err := s.document(ctx)
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(document.Repositories))
	for _, spec := range document.Repositories {
		entries = append(entries, projectEntry(document, spec))
	}
	sort.Slice(entries, func(left, right int) bool { return entries[left].Spec.ID < entries[right].Spec.ID })
	return entries, nil
}

// Get returns one repository's view, or nil when unknown.
func (s *Service) Get(ctx context.Context, repoID string) (*contracts.CatalogEntryView, error) {
	document, err := s.document(ctx)
	if err != nil {
		return nil, err
	}
	spec, ok := document.Repositories[repoID]
	if !ok {
		return nil, nil
	}
	view := s.view(document, spec)
	return &view, nil
}

// Entry returns the full catalog entry including scanned MCPs, or nil when the
// repository is unknown.
func (s *Service) Entry(ctx context.Context, repoID string) (*Entry, error) {
	document, err := s.document(ctx)
	if err != nil {
		return nil, err
	}
	spec, ok := document.Repositories[repoID]
	if !ok {
		return nil, nil
	}
	if _, synced := document.Checkouts[repoID]; !synced {
		return nil, nil
	}
	entry := projectEntry(document, spec)
	return &entry, nil
}

// CheckoutDirectory returns the local directory of a repository checkout.
func (s *Service) CheckoutDirectory(repoID string) string {
	return filepath.Join(s.root, repoID)
}

// FindMCP returns the scanned MCP entry for repoID/mcpID, or nil.
func (s *Service) FindMCP(ctx context.Context, repoID, mcpID string) (*contracts.CatalogMcp, error) {
	entry, err := s.Entry(ctx, repoID)
	if err != nil {
		return nil, err
	}
	if entry == nil {
		return nil, nil
	}
	mcp, ok := entry.Mcps[mcpID]
	if !ok {
		return nil, nil
	}
	return &mcp, nil
}

// view builds the API view of one repository.
func (s *Service) view(document Document, spec contracts.RepositorySpec) contracts.CatalogEntryView {
	entry := projectEntry(document, spec)
	view := contracts.CatalogEntryView{Spec: entry.Spec}
	if entry.Checkout != nil {
		checkout := *entry.Checkout
		// The checkout path is Manager-internal state and must not expose the
		// host filesystem layout through the public management API.
		checkout.Directory = ""
		checkout.RepoID = spec.ID
		checkout.Error = entry.Error
		checkout.Mcps = make([]contracts.CatalogMcp, 0, len(entry.Mcps))
		for _, mcp := range entry.Mcps {
			checkout.Mcps = append(checkout.Mcps, mcp)
		}
		sort.Slice(checkout.Mcps, func(i, j int) bool { return checkout.Mcps[i].ID < checkout.Mcps[j].ID })
		for _, record := range entry.Skills {
			checkout.Skills = append(checkout.Skills, record.Skill)
		}
		if checkout.Issues == nil {
			checkout.Issues = []contracts.RepositoryScanIssue{}
		}
		view.Checkout = &checkout
	}
	return view
}
