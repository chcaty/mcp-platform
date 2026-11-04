// Package market projects source listings and existing installations into a
// read-only directory. It owns neither source state nor runtime operations.
package market

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/mcp-platform/contracts"
)

// Source is a deliberately narrow projection of an authoritative source or
// deployment. Owner is the repository ID, local source identity, registration
// ID, or orphan deployment ID; it is hashed and never returned.
type Source struct {
	ID, Owner, DisplayName string
	Metadata               *contracts.MCPMetadata
	Origin                 contracts.MarketOrigin
	ServiceIDs             []string
	// ConfirmedServiceIDs match the currently registered runtime target, rather
	// than merely claiming the same global route name.
	ConfirmedServiceIDs []string
	State               string
	Instance            *contracts.MarketInstance
}

// Key is stable within a source and does not disclose a local directory path.
// It is a directory key only, never an authorization or runtime MCP ID.
func Key(kind, owner, id string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + owner + "\x00" + id))
	return kind + "-" + hex.EncodeToString(sum[:16])
}

func sourceKey(source Source) string {
	kind := source.Origin.Type
	if (kind == "deployment" || kind == "release") && source.Origin.RepoID != "" {
		kind = "repository"
	}
	return Key(kind, source.Owner, source.ID)
}

type projection struct {
	entry                             contracts.MarketEntry
	states                            []string
	tools, apps, playgroundTools      map[string]bool
	resources, prompts                map[string]bool
	instances                         map[string]contracts.MarketInstance
	instanceClaims, instanceConfirmed map[string][]string
}

// Build preserves source-qualified identities, groups endpoints and deployment
// instances, and attaches observations only to an unambiguous route owner.
func Build(sources []Source, observations []contracts.McpServiceCatalogEntry) []contracts.MarketEntry {
	sources = slices.Clone(sources)
	sort.SliceStable(sources, func(i, j int) bool {
		if a, b := sourceKey(sources[i]), sourceKey(sources[j]); a != b {
			return a < b
		}
		return originOrder(sources[i].Origin) < originOrder(sources[j].Origin)
	})
	groups := map[string]*projection{}
	claims, confirmed := map[string][]string{}, map[string][]string{}
	for _, source := range sources {
		if source.ID == "" {
			continue
		}
		key := sourceKey(source)
		item := groups[key]
		if item == nil {
			item = newProjection(key, source.ID)
			groups[key] = item
		}
		if item.entry.DisplayName == source.ID && source.DisplayName != "" {
			item.entry.DisplayName = source.DisplayName
		}
		if item.entry.Metadata == nil && source.Metadata != nil {
			// Configuration files are also an input boundary: do not assume every
			// persisted value previously passed a Console form or YAML validator.
			if info, err := contracts.NormalizeMCPMetadata(source.Metadata); err == nil {
				item.entry.Metadata = info
			}
		}
		if !slices.Contains(item.entry.Origins, source.Origin) {
			item.entry.Origins = append(item.entry.Origins, source.Origin)
		}
		if source.State != "" {
			item.states = append(item.states, source.State)
		}
		for _, id := range source.ServiceIDs {
			claims[id] = appendUnique(claims[id], key)
		}
		for _, id := range source.ConfirmedServiceIDs {
			confirmed[id] = appendUnique(confirmed[id], key)
		}
		if source.Instance != nil {
			instance := *source.Instance
			instance.ServiceIDs = sortedUnique(instance.ServiceIDs)
			item.instances[instance.ID] = instance
			for _, id := range instance.ServiceIDs {
				item.instanceClaims[id] = appendUnique(item.instanceClaims[id], instance.ID)
				if slices.Contains(source.ConfirmedServiceIDs, id) {
					item.instanceConfirmed[id] = appendUnique(item.instanceConfirmed[id], instance.ID)
				}
			}
		}
	}

	assigned := map[string]string{}
	for _, observed := range observations {
		owners := claims[observed.ID]
		unclaimed := len(owners) == 0
		if len(owners) == 0 {
			key := Key("unknown", observed.ID, observed.ID)
			if groups[key] == nil {
				item := newProjection(key, observed.ID)
				item.entry.DisplayName = firstNonEmpty(observed.DisplayName, observed.ID)
				item.entry.Origins = append(item.entry.Origins, contracts.MarketOrigin{Type: "unknown", McpID: observed.ID})
				groups[key] = item
			}
			owners = []string{key}
		}
		selected := owners
		if len(confirmed[observed.ID]) > 0 {
			selected = confirmed[observed.ID]
		}
		if len(owners) > 1 {
			for _, owner := range owners {
				groups[owner].entry.Conflicts = appendUnique(groups[owner].entry.Conflicts, "服务路由 "+observed.ID+" 被多个来源声明")
			}
		}
		if len(selected) != 1 {
			continue
		}
		// A globally unique desired name still does not prove that the live
		// route points at this source. Cached capabilities may also belong to a
		// previous target. Only a checked runtime identity can attribute them.
		if !unclaimed && len(confirmed[observed.ID]) == 0 {
			continue
		}
		item := groups[selected[0]]
		if item == nil {
			continue
		}
		assigned[observed.ID] = selected[0]
		item.entry.ServiceIDs = appendUnique(item.entry.ServiceIDs, observed.ID)
		item.states = append(item.states, string(observed.ObservedState))
		if len(observed.Conflicts) > 0 {
			item.entry.Conflicts = appendUnique(item.entry.Conflicts, "关联服务 "+observed.ID+" 存在来源冲突")
		}
		service := contracts.MarketService{ID: observed.ID, ObservedState: observed.ObservedState}
		if snapshot := observed.Capabilities; observed.ObservedState == contracts.ObservedConnected && snapshot != nil {
			service.Capabilities = summarizeCapabilities(snapshot)
			item.entry.Capabilities.Known = true
			collectToolCapabilities(snapshot.Tools, item.tools, item.apps, item.playgroundTools)
			collectCapabilities(item.resources, snapshot.Resources, "uri")
			collectCapabilities(item.prompts, snapshot.Prompts, "name")
		}
		item.entry.Services = append(item.entry.Services, service)
	}
	byMCP := map[string][]*projection{}
	for _, item := range groups {
		byMCP[item.entry.McpID] = append(byMCP[item.entry.McpID], item)
	}
	for _, items := range byMCP {
		if len(items) > 1 {
			for _, item := range items {
				item.entry.Conflicts = appendUnique(item.entry.Conflicts, "相同 MCP ID 来自多个来源，请确认接入来源")
			}
		}
	}
	entries := make([]contracts.MarketEntry, 0, len(groups))
	for key, item := range groups {
		for _, instance := range item.instances {
			visible := []string{}
			for _, id := range instance.ServiceIDs {
				if assigned[id] != key {
					continue
				}
				owners := item.instanceClaims[id]
				if len(item.instanceConfirmed[id]) > 0 {
					owners = item.instanceConfirmed[id]
				}
				if len(owners) == 1 && owners[0] == instance.ID {
					visible = append(visible, id)
				}
			}
			instance.ServiceIDs = visible
			item.entry.Instances = append(item.entry.Instances, instance)
		}
		for id, owners := range item.instanceClaims {
			if len(owners) > 1 {
				item.entry.Conflicts = appendUnique(item.entry.Conflicts, "服务路由 "+id+" 被多个部署实例声明")
			}
		}
		sort.Slice(item.entry.Instances, func(i, j int) bool { return item.entry.Instances[i].ID < item.entry.Instances[j].ID })
		sort.Slice(item.entry.Origins, func(i, j int) bool { return originOrder(item.entry.Origins[i]) < originOrder(item.entry.Origins[j]) })
		sort.Strings(item.entry.ServiceIDs)
		sort.Slice(item.entry.Services, func(i, j int) bool { return item.entry.Services[i].ID < item.entry.Services[j].ID })
		sort.Strings(item.entry.Conflicts)
		item.entry.DeploymentCount = len(item.entry.Instances)
		item.entry.ObservedState = observedState(item.states)
		item.entry.Capabilities.Tools = len(item.tools)
		item.entry.Capabilities.Apps = len(item.apps)
		item.entry.Capabilities.PlaygroundTools = len(item.playgroundTools)
		item.entry.Capabilities.Resources = len(item.resources)
		item.entry.Capabilities.Prompts = len(item.prompts)
		entries = append(entries, item.entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if a, b := strings.ToLower(entries[i].DisplayName), strings.ToLower(entries[j].DisplayName); a != b {
			return a < b
		}
		return entries[i].ID < entries[j].ID
	})
	return entries
}

func newProjection(key, id string) *projection {
	return &projection{entry: contracts.MarketEntry{ID: key, McpID: id, DisplayName: id, Origins: []contracts.MarketOrigin{}, ServiceIDs: []string{}, Services: []contracts.MarketService{}, Instances: []contracts.MarketInstance{}, Conflicts: []string{}}, tools: map[string]bool{}, apps: map[string]bool{}, playgroundTools: map[string]bool{}, resources: map[string]bool{}, prompts: map[string]bool{}, instances: map[string]contracts.MarketInstance{}, instanceClaims: map[string][]string{}, instanceConfirmed: map[string][]string{}}
}

func originOrder(origin contracts.MarketOrigin) string {
	priority := map[string]string{"repository": "0", "local": "1", "external": "2", "deployment": "3", "release": "4", "unknown": "5"}
	return priority[origin.Type] + origin.RepoID + "\x00" + origin.DeploymentID + "\x00" + origin.McpID
}

func observedState(states []string) string {
	has := func(state string) bool { return slices.Contains(states, state) }
	bad := has("error") || has("degraded") || has("unhealthy")
	if has("connected") {
		if bad {
			return "degraded"
		}
		return "connected"
	}
	if bad {
		return "error"
	}
	for _, state := range []string{"starting", "disabled", "stopped"} {
		if has(state) {
			return state
		}
	}
	return "discovered"
}

func collectCapabilities(target map[string]bool, values []any, field string) {
	for _, value := range values {
		name, _ := value.(string)
		if descriptor, ok := value.(map[string]any); ok {
			name, _ = descriptor[field].(string)
		}
		if name != "" {
			target[name] = true
		}
	}
}

func appendUnique(values []string, value string) []string {
	if value != "" && !slices.Contains(values, value) {
		return append(values, value)
	}
	return values
}

func sortedUnique(values []string) []string {
	result := []string{}
	for _, value := range values {
		result = appendUnique(result, value)
	}
	sort.Strings(result)
	return result
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// ValidateKey rejects oversized or malformed directory keys before a detail
// lookup; it does not reinterpret them as business MCP identifiers.
func ValidateKey(key string) error {
	for _, kind := range []string{"repository", "local", "external", "deployment", "unknown"} {
		if suffix, ok := strings.CutPrefix(key, kind+"-"); ok && len(suffix) == 32 {
			if _, err := hex.DecodeString(suffix); err == nil {
				return nil
			}
		}
	}
	return fmt.Errorf("invalid marketplace entry key")
}
