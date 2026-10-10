package control

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mcp-platform/contracts"

	"github.com/mcp-platform/manager/internal/platform"
)

// Create stores a new publication from input, rejecting a duplicate id, an
// invalid id or an invalid draft.
func (p *ToolPublications) Create(ctx context.Context, input PublicationInput) (*contracts.ToolPublication, error) {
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
	if _, err := p.store.Mutate(ctx, func(document *PublicationsDocument) error {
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
func (p *ToolPublications) Update(ctx context.Context, id string, input PublicationInput) (*contracts.ToolPublication, error) {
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
	if _, err := p.store.Mutate(ctx, func(document *PublicationsDocument) error {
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
func (p *ToolPublications) Delete(ctx context.Context, id string) error {
	publicationID, err := validatePublicationID(id, "id")
	if err != nil {
		return err
	}
	_, err = p.store.Mutate(ctx, func(document *PublicationsDocument) error {
		delete(document.Publications, publicationID)
		return nil
	})
	return err
}

// Activate publishes a new immutable revision from the resolved bindings. The
// previous active revision is preserved as PreviousRevision and the new
// revision number is one greater than the one it replaces.
func (p *ToolPublications) Activate(ctx context.Context, id string, tools []contracts.ToolPublicationBinding) (*contracts.ToolPublication, error) {
	if len(tools) == 0 {
		return nil, errors.New("A publication must contain at least one tool")
	}
	publicationID, err := validatePublicationID(id, "id")
	if err != nil {
		return nil, err
	}
	// Deep-copied so the published revision can never be mutated in place by the
	// caller that supplied the bindings.
	published, err := platform.DeepClone(tools)
	if err != nil {
		return nil, err
	}
	publishedAt := publicationTimestamp()
	if _, err := p.store.Mutate(ctx, func(document *PublicationsDocument) error {
		current, exists := document.Publications[publicationID]
		if !exists {
			return fmt.Errorf("Unknown tool publication: %s", publicationID)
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
	}); err != nil {
		return nil, err
	}
	return p.Get(publicationID), nil
}

// ActiveRoutes returns the gateway route publications for every enabled
// publication with an active revision, keyed by publication id. Disabled
// publications and publications without a revision are omitted.
func (p *ToolPublications) ActiveRoutes() map[string]contracts.RouteToolPublication {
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
		descriptor, err := platform.DeepClone(cloned[index].Descriptor)
		if err != nil {
			descriptor = nil
		}
		cloned[index].Descriptor = descriptor
	}
	return cloned
}
