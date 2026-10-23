package servicecatalog

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mcp-platform/contracts"
)

// buildServiceCatalogEntry projects one service id from its candidate group,
// preserving the stable identity of the previous entry when it exists.
func buildServiceCatalogEntry(id string, group []Candidate, previous contracts.McpServiceCatalogEntry, existed bool, now string) contracts.McpServiceCatalogEntry {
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
func serviceCatalogDesiredState(group []Candidate, previous contracts.McpServiceCatalogEntry, existed bool) contracts.McpServiceDesiredState {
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
func serviceCatalogObservedState(group []Candidate) contracts.McpServiceObservedState {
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
