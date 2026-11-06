package toolpublication

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/jsonvalue"
)

// Create stores a new publication from input, rejecting a duplicate id, an
// invalid id or an invalid draft.
func (p *Store) Create(ctx context.Context, input Input) (*contracts.ToolPublication, error) {
	id, err := validatePublicationID(input.ID, "id")
	if err != nil {
		return nil, err
	}
	displayName, err := publicationNonEmpty(input.DisplayName, "displayName")
	if err != nil {
		return nil, err
	}
	draft, err := validatePublicationDraft(input.Draft)
	if err != nil {
		return nil, err
	}
	now := publicationTimestamp()
	if _, err := p.store.Mutate(ctx, func(document *Document) error {
		if _, exists := document.Publications[id]; exists {
			return fmt.Errorf("Tool publication already exists: %s", id)
		}
		if document.Publications == nil {
			document.Publications = map[string]contracts.ToolPublication{}
		}
		document.Publications[id] = contracts.ToolPublication{
			ID:          id,
			DisplayName: displayName,
			Description: strings.TrimSpace(input.Description),
			Enabled:     input.Enabled,
			Draft:       draft,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return p.Get(id), nil
}

// Update replaces the editable fields of an existing publication. Published
// revisions are never touched: only Activate installs a new revision.
func (p *Store) Update(ctx context.Context, id string, input Input) (*contracts.ToolPublication, error) {
	publicationID, err := validatePublicationID(id, "id")
	if err != nil {
		return nil, err
	}
	displayName, err := publicationNonEmpty(input.DisplayName, "displayName")
	if err != nil {
		return nil, err
	}
	draft, err := validatePublicationDraft(input.Draft)
	if err != nil {
		return nil, err
	}
	now := publicationTimestamp()
	if _, err := p.store.Mutate(ctx, func(document *Document) error {
		current, exists := document.Publications[publicationID]
		if !exists {
			return fmt.Errorf("Unknown tool publication: %s", publicationID)
		}
		current.DisplayName = displayName
		current.Description = strings.TrimSpace(input.Description)
		current.Enabled = input.Enabled
		current.Draft = draft
		current.UpdatedAt = now
		document.Publications[publicationID] = current
		return nil
	}); err != nil {
		return nil, err
	}
	return p.Get(publicationID), nil
}

// Delete removes a publication. Deleting an unknown id is a no-op, matching the
// TypeScript store, whose delete reports a boolean instead of throwing.
func (p *Store) Delete(ctx context.Context, id string) error {
	publicationID, err := validatePublicationID(id, "id")
	if err != nil {
		return err
	}
	_, err = p.store.Mutate(ctx, func(document *Document) error {
		delete(document.Publications, publicationID)
		return nil
	})
	return err
}

// Activate publishes bindings resolved from expected while its draft still matches.
func (p *Store) Activate(ctx context.Context, expected contracts.ToolPublication, tools []contracts.ToolPublicationBinding) (*contracts.ToolPublication, error) {
	if len(tools) == 0 {
		return nil, errors.New("A publication must contain at least one tool")
	}
	publicationID, err := validatePublicationID(expected.ID, "id")
	if err != nil {
		return nil, err
	}
	// Deep-copied so the published revision can never be mutated in place by the
	// caller that supplied the bindings.
	published, err := jsonvalue.Clone(tools)
	if err != nil {
		return nil, err
	}
	publishedAt := publicationTimestamp()
	document, err := p.store.Mutate(ctx, func(document *Document) error {
		current, exists := document.Publications[publicationID]
		if !exists {
			return fmt.Errorf("Unknown tool publication: %s", publicationID)
		}
		if current.CreatedAt != expected.CreatedAt || !slices.Equal(current.Draft, expected.Draft) {
			return errors.New("tool publication changed during resolution; reload it before publishing")
		}
		revision := 1
		if current.ActiveRevision != nil {
			revision = current.ActiveRevision.Revision + 1
		}
		next := current
		if current.ActiveRevision != nil {
			next.PreviousRevision = current.ActiveRevision
		}
		next.ActiveRevision = &contracts.ToolPublicationRevision{
			Revision:    revision,
			PublishedAt: publishedAt,
			Tools:       published,
		}
		next.UpdatedAt = publishedAt
		document.Publications[publicationID] = next
		return nil
	})
	if err != nil {
		return nil, err
	}
	activated := clonePublication(document.Publications[publicationID])
	return &activated, nil
}

// ActiveRoutes returns the gateway route publications for every enabled
// publication with an active revision, keyed by publication id. Disabled
// publications and publications without a revision are omitted.
func (p *Store) ActiveRoutes() map[string]contracts.RouteToolPublication {
	document := p.store.Get()
	routes := make(map[string]contracts.RouteToolPublication, len(document.Publications))
	for id, publication := range document.Publications {
		if !publication.Enabled || publication.ActiveRevision == nil {
			continue
		}
		routes[id] = contracts.RouteToolPublication{
			DisplayName: publication.DisplayName,
			Revision:    publication.ActiveRevision.Revision,
			Tools:       cloneRouteBindings(publication.ActiveRevision.Tools),
		}
	}
	return routes
}

// cloneRouteBindings copies the bindings of one published revision for a route.
//
// Copying the slice alone left every binding's `Descriptor any` — the JSON object
// the data plane routes on — shared with the document the route was projected
// from, so a caller could edit a route's descriptor in place. The descriptors are
// deep-copied here for the same reason cloneRevision deep-copies a revision.
//
// The result is always non-nil so an empty tool list marshals as [], never null.
// A descriptor the JSON clone cannot represent is dropped rather than aliased:
// these come out of the JSON-backed state store, so the failure is unreachable,
// and an alias is the one answer that is definitely wrong.
func cloneRouteBindings(bindings []contracts.ToolPublicationBinding) []contracts.ToolPublicationBinding {
	cloned := make([]contracts.ToolPublicationBinding, len(bindings))
	copy(cloned, bindings)
	for index := range cloned {
		descriptor, err := jsonvalue.Clone(cloned[index].Descriptor)
		if err != nil {
			descriptor = nil
		}
		cloned[index].Descriptor = descriptor
	}
	return cloned
}
