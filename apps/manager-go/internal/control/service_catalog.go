package control

// This file ports the removed apps/manager/src/service-catalog.ts (plus the read shapes of
// http/service-inventory-routes.ts) to Go. The catalog is the durable
// control-plane projection of every Gateway route; the source-specific managers
// stay authoritative and Reconcile only rebuilds that projection.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

// ServiceCatalogDocument is the persisted unified catalog.
type ServiceCatalogDocument struct {
	// Version is the document schema version; it is always 1.
	Version int `json:"version"`
	// Services holds every cataloged service, keyed by service id. The field
	// and JSON name match the Node.js implementation (`services`), so a document
	// written by either is read by the other.
	Services map[string]contracts.McpServiceCatalogEntry `json:"services"`
}

// UnmarshalJSON also accepts the legacy `entries` collection.
//
// The collection was renamed to `services` to match the Node.js document shape;
// a document written by an earlier Go build must not silently decode as empty,
// so the old key is read when the new one is absent.
func (d *ServiceCatalogDocument) UnmarshalJSON(data []byte) error {
	var raw struct {
		Version  int                                         `json:"version"`
		Services map[string]contracts.McpServiceCatalogEntry `json:"services"`
		Entries  map[string]contracts.McpServiceCatalogEntry `json:"entries"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	d.Version = raw.Version
	d.Services = raw.Services
	if d.Services == nil {
		d.Services = raw.Entries
	}
	return nil
}

// CreateDefaultServiceCatalog returns the empty catalog document.
func CreateDefaultServiceCatalog() ServiceCatalogDocument {
	return ServiceCatalogDocument{Version: 1, Services: map[string]contracts.McpServiceCatalogEntry{}}
}

// NormalizeServiceCatalogDocument repairs a decoded document, forcing the schema
// version and a non-nil entry map.
func NormalizeServiceCatalogDocument(value ServiceCatalogDocument) ServiceCatalogDocument {
	if value.Services == nil {
		value.Services = map[string]contracts.McpServiceCatalogEntry{}
	}
	value.Version = 1
	return value
}

// CatalogCandidate is one source's proposal for a service id.
type CatalogCandidate struct {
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

// ServiceCatalog is the durable control-plane view of every gateway route.
type ServiceCatalog struct {
	store database.StateStore[ServiceCatalogDocument]
}

var errServiceCatalogUnchanged = errors.New("service catalog unchanged")

// NewServiceCatalog wraps a state store with the catalog semantics.
func NewServiceCatalog(store database.StateStore[ServiceCatalogDocument]) *ServiceCatalog {
	return &ServiceCatalog{store: store}
}

// Load reads the persisted document. It must be called before Reconcile or
// Remove.
func (c *ServiceCatalog) Load(ctx context.Context) error {
	document, err := c.store.Load(ctx)
	if err != nil {
		return err
	}
	slog.Debug("service catalog loaded", "count", len(document.Services))
	return nil
}

// List returns every catalog entry sorted by id.
func (c *ServiceCatalog) List() []contracts.McpServiceCatalogEntry {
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
func (c *ServiceCatalog) Get(id string) *contracts.McpServiceCatalogEntry {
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
func (c *ServiceCatalog) Reconcile(ctx context.Context, candidates []CatalogCandidate) error {
	if err := database.EnsureLoaded(ctx, c.store); err != nil {
		return err
	}
	now := serviceCatalogTimestamp()

	grouped := map[string][]CatalogCandidate{}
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

	_, err := c.store.Mutate(ctx, func(document *ServiceCatalogDocument) error {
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
func (c *ServiceCatalog) Remove(ctx context.Context, id string) error {
	serviceID := strings.TrimSpace(id)
	if serviceID == "" {
		return errors.New("id is required")
	}
	if err := database.EnsureLoaded(ctx, c.store); err != nil {
		return err
	}
	_, err := c.store.Mutate(ctx, func(document *ServiceCatalogDocument) error {
		delete(document.Services, serviceID)
		return nil
	})
	return err
}

// buildServiceCatalogEntry projects one service id from its candidate group,
// preserving the stable identity of the previous entry when it exists.
func buildServiceCatalogEntry(id string, group []CatalogCandidate, previous contracts.McpServiceCatalogEntry, existed bool, now string) contracts.McpServiceCatalogEntry {
	origins := make([]contracts.McpServiceOrigin, 0, len(group))
	seenOrigins := map[string]bool{}
	owners := make([]string, 0, len(group))
	seenOwners := map[string]bool{}
	errorMessage := ""
	var capabilities *contracts.McpCapabilitySnapshot
	for _, candidate := range group {
		for _, origin := range candidate.Origins {
			key := contracts.CanonicalJSON(origin)
			if !seenOrigins[key] {
				seenOrigins[key] = true
				origins = append(origins, origin)
			}
			owner := serviceOriginIdentity(origin)
			if owner != "unknown" && !seenOwners[owner] {
				seenOwners[owner] = true
				owners = append(owners, owner)
			}
		}
		if errorMessage == "" {
			errorMessage = candidate.Error
		}
		if capabilities == nil {
			capabilities = candidate.Capabilities
		}
	}
	if capabilities == nil && existed {
		// Grace: a source that is temporarily unreachable keeps its last
		// successful capability snapshot instead of losing it.
		capabilities = previous.Capabilities
	}
	if capabilities != nil && existed && previous.Capabilities != nil {
		currentSnapshot := *capabilities
		previousSnapshot := *previous.Capabilities
		currentSnapshot.CapturedAt = ""
		previousSnapshot.CapturedAt = ""
		if reflect.DeepEqual(currentSnapshot, previousSnapshot) {
			capabilities = previous.Capabilities
		}
	}

	state := serviceCatalogObservedState(group)
	displayName := strings.TrimSpace(group[0].DisplayName)
	if displayName == "" {
		displayName = id
	}

	entry := contracts.McpServiceCatalogEntry{
		UID:           uuid.NewString(),
		ID:            id,
		DisplayName:   displayName,
		Origins:       origins,
		DesiredState:  serviceCatalogDesiredState(group, previous, existed),
		ObservedState: state,
		Conflicts:     []string{},
		Error:         errorMessage,
		FirstSeenAt:   now,
		LastSeenAt:    now,
		UpdatedAt:     now,
		Capabilities:  capabilities,
	}
	if existed {
		if previous.UID != "" {
			entry.UID = previous.UID
		}
		if previous.FirstSeenAt != "" {
			entry.FirstSeenAt = previous.FirstSeenAt
		}
		entry.LastConnectedAt = previous.LastConnectedAt
		entry.LastSeenAt = previous.LastSeenAt
		entry.UpdatedAt = previous.UpdatedAt
	}
	if state == contracts.ObservedConnected && (!existed || previous.ObservedState != contracts.ObservedConnected || previous.LastConnectedAt == "") {
		entry.LastConnectedAt = now
	}
	if len(owners) > 1 {
		entry.Conflicts = []string{fmt.Sprintf("服务 ID %s 同时由 %d 个来源占用", id, len(owners))}
	}
	if existed && !reflect.DeepEqual(entry, previous) {
		entry.LastSeenAt = now
		entry.UpdatedAt = now
	}
	return entry
}

// serviceCatalogDesiredState mirrors desiredState() in service-catalog.ts: any
// source that wants the service enabled wins, then any source that wants it
// disabled, otherwise the state the entry already had is kept and the service
// stays merely cataloged.
func serviceCatalogDesiredState(group []CatalogCandidate, previous contracts.McpServiceCatalogEntry, existed bool) contracts.McpServiceDesiredState {
	for _, candidate := range group {
		if candidate.DesiredState == contracts.DesiredEnabled {
			return contracts.DesiredEnabled
		}
	}
	for _, candidate := range group {
		if candidate.DesiredState == contracts.DesiredDisabled {
			return contracts.DesiredDisabled
		}
	}
	if existed && previous.DesiredState != "" {
		return previous.DesiredState
	}
	return contracts.DesiredCataloged
}

// serviceCatalogObservedState mirrors observedState() in service-catalog.ts. The
// Manager-side candidate carries the registry snapshot state, so a connected
// candidate is reported first, followed by the TS precedence order.
func serviceCatalogObservedState(group []CatalogCandidate) contracts.McpServiceObservedState {
	states := make([]contracts.McpServiceObservedState, 0, len(group))
	for _, candidate := range group {
		if candidate.ObservedState != "" {
			states = append(states, candidate.ObservedState)
		}
	}
	for _, want := range []contracts.McpServiceObservedState{
		contracts.ObservedConnected,
		contracts.ObservedError,
		contracts.ObservedDegraded,
		contracts.ObservedStarting,
		contracts.ObservedStopped,
		contracts.ObservedDiscovered,
		contracts.ObservedDisabled,
	} {
		for _, state := range states {
			if state == want {
				return want
			}
		}
	}
	return contracts.ObservedDiscovered
}

// serviceOriginIdentity mirrors originIdentity() in service-catalog.ts. A
// repository origin and the deployment origin of the same MCP share one
// identity, so a managed service is not reported as its own conflict.
func serviceOriginIdentity(origin contracts.McpServiceOrigin) string {
	switch origin.Type {
	case "repository", "deployment":
		return "repository:" + origin.RepoID + ":" + origin.McpID
	case "local":
		location := origin.Directory
		if location == "" {
			location = origin.ManifestPath
		}
		if location == "" {
			location = "unknown"
		}
		return "local:" + location
	case "external":
		return "external:" + origin.Transport + ":" + origin.Target
	case "registry":
		return "registry:" + origin.RegistryURL + ":" + origin.ServerName
	default:
		return "unknown"
	}
}

// serviceCatalogTimestamp renders the current UTC time as RFC3339.
func serviceCatalogTimestamp() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// cloneServiceEntry copies an entry's slices so callers cannot mutate the
// store's in-memory document through a returned value. The copies are always
// non-nil so an empty list still marshals as [], like the TypeScript entry.
func cloneServiceEntry(entry contracts.McpServiceCatalogEntry) contracts.McpServiceCatalogEntry {
	cloned := entry
	cloned.Origins = make([]contracts.McpServiceOrigin, len(entry.Origins))
	copy(cloned.Origins, entry.Origins)
	cloned.Conflicts = make([]string, len(entry.Conflicts))
	copy(cloned.Conflicts, entry.Conflicts)
	return cloned
}
