package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/authz"
	"github.com/mcp-platform/gateway/internal/registry"
)

type publicationRoute struct {
	id              string
	document        contracts.RouteToolPublication
	internalManager bool
}

// ServePublication keeps immutable publication policy on a request-local handler.
// The shared handler remains safe for concurrent aggregate and publication calls.
func (h *Handler) ServePublication(w http.ResponseWriter, r *http.Request, user *contracts.UserContext, requestID, id string, publication contracts.RouteToolPublication, internalManager bool) {
	routed := *h
	routed.publication = &publicationRoute{id: id, document: publication, internalManager: internalManager}
	routed.ServeMCP(w, r, user, requestID, "")
}

func (h *Handler) publicationGrant() string {
	if h.publication == nil {
		return ""
	}
	return "publication:" + h.publication.id
}

func (h *Handler) resourceScope() string { return h.publicationGrant() }

func (h *Handler) publicationProblem(user *contracts.UserContext) string {
	if h.publication == nil {
		return ""
	}
	if !h.publication.internalManager && !authz.Allowed(h.grants(), user, h.publicationGrant(), "discover") {
		return fmt.Sprintf("Not authorized to access tool publication %s: caller %s lacks the discover grant", h.publication.id, user.Subject)
	}
	for _, binding := range h.publication.document.Tools {
		source := h.registry.Get(binding.SourceServerID)
		if source == nil || source.Status != registry.StatusConnected {
			return fmt.Sprintf("Source MCP server %s is not connected", binding.SourceServerID)
		}
		var found *registry.Tool
		for i := range source.Tools {
			if source.Tools[i].Name == binding.SourceToolName {
				found = &source.Tools[i]
				break
			}
		}
		if found == nil {
			return fmt.Sprintf("Source tool %s/%s no longer exists", binding.SourceServerID, binding.SourceToolName)
		}
		sum := sha256.Sum256([]byte(contracts.CanonicalJSON(toolDescriptor(*found))))
		if hex.EncodeToString(sum[:]) != binding.DescriptorSHA256 {
			return fmt.Sprintf("Source tool %s/%s changed after publication", binding.SourceServerID, binding.SourceToolName)
		}
	}
	return ""
}

// downstreamDescriptor returns the downstream object a snapshot entry was parsed
// from, falling back to a projection of the typed struct when the entry kept no
// raw form.
//
// `tools/list`, `resources/list` and `prompts/list` must return the advertised
// entry unchanged: MCP declares members the Gateway does not route on
// (`arguments`, `title`, `annotations`, `size`, `_meta`), and a caller renders
// its UI from them. The returned map is the snapshot's own value, so callers
// treat it as read-only.
func downstreamDescriptor(descriptor map[string]any, typed any) map[string]any {
	if descriptor != nil {
		return descriptor
	}
	raw, _ := json.Marshal(typed)
	var fallback map[string]any
	_ = json.Unmarshal(raw, &fallback)
	return fallback
}

func toolDescriptor(tool registry.Tool) map[string]any {
	return downstreamDescriptor(tool.Descriptor, tool)
}

func (h *Handler) publicationBinding(name string) *contracts.ToolPublicationBinding {
	if h.publication == nil {
		return nil
	}
	for _, binding := range h.publication.document.Tools {
		if binding.ExposedName == name {
			return &binding
		}
	}
	return nil
}

func (h *Handler) publicationResourceOwner(ctx context.Context, user *contracts.UserContext, uri string) *registry.ServerSnapshot {
	owners := map[string]bool{}
	baseOwners := map[string]bool{}
	base := contracts.AppBaseURI(uri)
	for _, binding := range h.publication.document.Tools {
		descriptor, _ := binding.Descriptor.(map[string]any)
		meta, _ := descriptor["_meta"].(map[string]any)
		for _, candidate := range contracts.AppResourceURIs(meta) {
			if candidate == uri {
				owners[binding.SourceServerID] = true
			}
			if strings.HasPrefix(uri, "ui://") && strings.HasPrefix(candidate, "ui://") && contracts.AppBaseURI(candidate) == base {
				baseOwners[binding.SourceServerID] = true
			}
		}
	}
	if h.learned != nil {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		learned, _ := h.learned.Owners(ctx, contracts.LearnedResourceKey(user, uri, h.resourceScope()))
		for _, id := range learned {
			owners[id] = true
		}
	}
	visible := h.visibleServers(user, "")
	filter := func(candidates map[string]bool) []*registry.ServerSnapshot {
		var matches []*registry.ServerSnapshot
		for _, snapshot := range visible {
			if candidates[snapshot.ID] {
				// A pointer to the loop variable would alias every iteration.
				matched := snapshot
				matches = append(matches, &matched)
			}
		}
		return matches
	}
	matches := filter(owners)
	if len(matches) == 0 {
		matches = filter(baseOwners)
	}
	if len(matches) != 1 {
		return nil
	}
	return matches[0]
}
