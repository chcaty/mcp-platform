package contracts

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"regexp"
	"sort"
	"strings"
)

// LearnedResourceMaxEntries bounds ownership bindings across legacy and runtime
// records, both in a local cache and during shared-store retention.
const LearnedResourceMaxEntries = 5000

// learnedResourceKeyPattern is the hex digest a push must carry. The wire value
// is the digest, not the identity: the Manager never learns who asked for what.
var learnedResourceKeyPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

var learnedResourceTargetPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

func (entry LearnedResourceEntry) Owner() LearnedResourceOwner {
	return LearnedResourceOwner{ServerID: entry.ServerID, PodID: entry.PodID, TargetID: entry.TargetID}
}

// IsLearnedResourceOwner validates the complete runtime binding. Pod IDs without
// a stable target digest are rejected instead of silently becoming server-wide.
func IsLearnedResourceOwner(owner LearnedResourceOwner) bool {
	if strings.TrimSpace(owner.ServerID) == "" || len(owner.ServerID) > 256 || len(owner.PodID) > 256 {
		return false
	}
	if owner.TargetID == "" {
		return owner.PodID == ""
	}
	return learnedResourceTargetPattern.MatchString(owner.TargetID)
}

// MergeLearnedResourceOwners keeps every distinct runtime, while allowing a
// precise binding to supersede an older server-only row for the same server.
func MergeLearnedResourceOwners(groups ...[]LearnedResourceOwner) []LearnedResourceOwner {
	seen := map[LearnedResourceOwner]bool{}
	precise := map[string]bool{}
	for _, owners := range groups {
		for _, owner := range owners {
			seen[owner] = true
			if owner.TargetID != "" {
				precise[owner.ServerID] = true
			}
		}
	}
	result := make([]LearnedResourceOwner, 0, len(seen))
	for owner := range seen {
		if owner.TargetID != "" || !precise[owner.ServerID] {
			result = append(result, owner)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		left, right := result[i], result[j]
		if left.ServerID != right.ServerID {
			return left.ServerID < right.ServerID
		}
		if left.PodID != right.PodID {
			return left.PodID < right.PodID
		}
		return left.TargetID < right.TargetID
	})
	return result
}

func LearnedResourceServerIDs(owners []LearnedResourceOwner) []string {
	seen := map[string]bool{}
	ids := make([]string, 0, len(owners))
	for _, owner := range owners {
		if !seen[owner.ServerID] {
			seen[owner.ServerID] = true
			ids = append(ids, owner.ServerID)
		}
	}
	sort.Strings(ids)
	return ids
}

// LearnedResourceKey derives the opaque shared-store key for one resource URI.
//
// It is `sha256(issuer \0 subject [\0 scope] \0 uri)` as lowercase hex, exactly
// as `learnedResourceKey` in the removed apps/gateway/src/learned-resources.ts. The identity
// is part of the digest on purpose: one user's generated-resource routing must
// never be visible to another, and the Manager must never see the URI itself.
func LearnedResourceKey(user *UserContext, uri string, scope string) string {
	var builder strings.Builder
	if user != nil {
		builder.WriteString(user.Issuer)
		builder.WriteByte(0)
		builder.WriteString(user.Subject)
	} else {
		builder.WriteByte(0)
	}
	if scope != "" {
		builder.WriteByte(0)
		builder.WriteString(scope)
	}
	builder.WriteByte(0)
	builder.WriteString(uri)
	sum := sha256.Sum256([]byte(builder.String()))
	return hex.EncodeToString(sum[:])
}

// IsLearnedResourceKey reports whether a value is a lowercase sha256 hex digest.
func IsLearnedResourceKey(key string) bool {
	return learnedResourceKeyPattern.MatchString(key)
}

// IsLearnedResourcePush validates a push body, mirroring `isLearnedResourcePush`.
//
// It rejects the whole batch on a single malformed entry rather than dropping
// the bad record: a partially accepted push would leave a resource routable on
// one replica and not another.
func IsLearnedResourcePush(value any) bool {
	object, ok := value.(map[string]any)
	if !ok {
		return false
	}
	entries, ok := object["entries"].([]any)
	if !ok {
		return false
	}
	for _, entry := range entries {
		record, ok := entry.(map[string]any)
		if !ok {
			return false
		}
		key, _ := record["key"].(string)
		if !IsLearnedResourceKey(key) {
			return false
		}
		serverID, _ := record["serverId"].(string)
		owner := LearnedResourceOwner{ServerID: serverID}
		if value, exists := record["podId"]; exists {
			var ok bool
			owner.PodID, ok = value.(string)
			if !ok {
				return false
			}
		}
		if value, exists := record["targetId"]; exists {
			var ok bool
			owner.TargetID, ok = value.(string)
			if !ok {
				return false
			}
		}
		if !IsLearnedResourceOwner(owner) {
			return false
		}
		// The TypeScript check is `typeof ttlMs === "number" && Number.isFinite &&
		// > 0`, so a numeric string is not a TTL.
		ttl, ok := record["ttlMs"].(float64)
		if !ok || ttl <= 0 || math.IsInf(ttl, 0) || math.IsNaN(ttl) || ttl != math.Trunc(ttl) {
			return false
		}
	}
	return true
}

// maxLinkedResourceURILength bounds one URI taken from a tool result. A tool
// result is downstream-controlled input, so an unbounded URI would let a server
// inflate every replica's routing table.
const maxLinkedResourceURILength = 8192

// LinkedResourceUris extracts the `resource_link` URIs of a tool result.
//
// A generated file is commonly returned as a resource_link block and never
// appears in `resources/list`, so its owner has to be learned from the tool call
// itself (mirrors `linkedResourceUris` in gateway.ts).
func LinkedResourceUris(result any) []string {
	object, ok := result.(map[string]any)
	if !ok {
		return nil
	}
	content, ok := object["content"].([]any)
	if !ok {
		return nil
	}
	seen := make(map[string]bool, len(content))
	uris := make([]string, 0, len(content))
	for _, item := range content {
		block, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if blockType, _ := block["type"].(string); blockType != "resource_link" {
			continue
		}
		uri, ok := block["uri"].(string)
		if !ok || uri == "" || len(uri) > maxLinkedResourceURILength || seen[uri] {
			continue
		}
		seen[uri] = true
		uris = append(uris, uri)
	}
	return uris
}

// AppResourceURIs returns the App resource URIs a tool's `_meta` declares.
//
// An MCP App publishes its HTML resource through tool metadata rather than
// through `resources/list`, so a read of that URI has to be routed from the tool
// descriptor. `meta` is the tool's `_meta` object.
func AppResourceURIs(meta map[string]any) []string {
	if meta == nil {
		return nil
	}
	ui, _ := meta["ui"].(map[string]any)
	candidates := []any{
		ui["resourceUri"],
		meta["ui/resourceUri"],
		meta["openai/outputTemplate"],
	}
	seen := make(map[string]bool, len(candidates))
	uris := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		uri, ok := candidate.(string)
		if !ok || uri == "" || seen[uri] {
			continue
		}
		seen[uri] = true
		uris = append(uris, uri)
	}
	return uris
}

// AppBaseURI strips an App URI's cache-busting query and fragment.
//
// MCP Apps version their HTML resource URI with `?build=<hash>`, and ownership
// does not depend on that hash: a host may hold any build, and a sibling replica
// may have connected at a different time. Non-`ui://` URIs keep exact matching —
// a generated file is versioned by content and stays owned by its producer.
func AppBaseURI(uri string) string {
	if !strings.HasPrefix(uri, "ui://") {
		return uri
	}
	if index := strings.IndexAny(uri, "?#"); index >= 0 {
		return uri[:index]
	}
	return uri
}
