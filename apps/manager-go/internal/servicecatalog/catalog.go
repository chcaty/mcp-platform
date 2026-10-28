// Package servicecatalog stores the durable control-plane view of Gateway routes.
// Source-specific managers remain authoritative; Reconcile rebuilds the view.
package servicecatalog

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"sort"
	"strings"

	"github.com/mcp-platform/contracts"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

// Candidate is one source's proposal for a service id.
type Candidate struct {
	// ID is the service id the source claims.
	ID string
	// DisplayName is the name the source proposes for the service.
	DisplayName string
	// Origins lists the source identities that claim the service.
	Origins []contracts.McpServiceOrigin
	// DesiredState is the lifecycle state the source wants for the service.
	DesiredState contracts.McpServiceDesiredState
	// ObservedState is the state the source last observed.
	ObservedState contracts.McpServiceObservedState
	// Error is the last failure the source reported, if any.
	Error string
	// Capabilities is the capability snapshot the source captured while the
	// route was connected; nil when the source has no fresh snapshot.
	Capabilities *contracts.McpCapabilitySnapshot
}

// Catalog is the durable control-plane view of every gateway route.
type Catalog struct {
	store statestore.Store[Document]
}

var errServiceCatalogUnchanged = errors.New("service catalog unchanged")

// New wraps a state store with the catalog semantics.
func New(store statestore.Store[Document]) *Catalog {
	return &Catalog{store: store}
}

// Load reads the persisted document. It must be called before Reconcile or
// Remove.
func (c *Catalog) Load(ctx context.Context) error {
	document, err := c.store.Load(ctx)
	if err != nil {
		return err
	}
	slog.Debug("service catalog loaded", "count", len(document.Services))
	return nil
}

// List returns every catalog entry sorted by id.
func (c *Catalog) List() []contracts.McpServiceCatalogEntry {
	document := c.store.Get()
	entries := make([]contracts.McpServiceCatalogEntry, 0, len(document.Services))
	for _, entry := range document.Services {
		entries = append(entries, cloneServiceEntry(entry))
	}
	sort.Slice(entries, func(left, right int) bool {
		return entries[left].ID < entries[right].ID
	})
	return entries
}

// Get returns one catalog entry, or nil when the id is unknown.
func (c *Catalog) Get(id string) *contracts.McpServiceCatalogEntry {
	entry, ok := c.store.Get().Services[id]
	if !ok {
		return nil
	}
	cloned := cloneServiceEntry(entry)
	return &cloned
}

// Reconcile rebuilds the projection from the current candidates, preserving
// firstSeenAt, the stable uid, the last connected timestamp and the last
// successful capability snapshot of entries that are still claimed. An entry
// whose sources disappeared is dropped, exactly like synchronize() in
// service-catalog.ts. Conflicts are computed when more than one source claims
// one id.
//
// The caller supplies the equivalent of the TS snapshot-derived candidates: a
// Gateway route with no configured source must be passed as a candidate too
// (with an "unknown" origin) or it will not appear in the catalog.
func (c *Catalog) Reconcile(ctx context.Context, candidates []Candidate) error {
	if err := statestore.EnsureLoaded(ctx, c.store); err != nil {
		return err
	}
	now := serviceCatalogTimestamp()

	grouped := map[string][]Candidate{}
	order := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		id := strings.TrimSpace(candidate.ID)
		if _, seen := grouped[id]; !seen {
			order = append(order, id)
		}
		candidate.ID = id
		grouped[id] = append(grouped[id], candidate)
	}
	sort.Strings(order)

	_, err := c.store.Mutate(ctx, func(document *Document) error {
		next := make(map[string]contracts.McpServiceCatalogEntry, len(grouped))
		for _, id := range order {
			previous, existed := document.Services[id]
			entry := buildServiceCatalogEntry(id, grouped[id], previous, existed, now)
			if len(entry.Conflicts) > 0 && (!existed || !reflect.DeepEqual(entry.Conflicts, previous.Conflicts)) {
				slog.Warn("service catalog source conflict", "service", id, "conflicts", entry.Conflicts)
			}
			next[id] = entry
		}
		if reflect.DeepEqual(document.Services, next) {
			return errServiceCatalogUnchanged
		}
		document.Services = next
		return nil
	})
	if errors.Is(err, errServiceCatalogUnchanged) {
		return nil
	}
	return err
}

// Remove forgets an entry. Removing an unknown id is a no-op.
func (c *Catalog) Remove(ctx context.Context, id string) error {
	serviceID := strings.TrimSpace(id)
	if serviceID == "" {
		return errors.New("id is required")
	}
	if err := statestore.EnsureLoaded(ctx, c.store); err != nil {
		return err
	}
	_, err := c.store.Mutate(ctx, func(document *Document) error {
		delete(document.Services, serviceID)
		return nil
	})
	return err
}
