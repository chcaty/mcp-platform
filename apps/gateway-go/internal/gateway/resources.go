package gateway

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/mcpmeta"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/yosida95/uritemplate/v3"
)

// rememberLinkedResources records the owner of every `resource_link` a tool
// result referenced.
//
// A generated file is commonly returned as a resource_link block and never
// appears in `resources/list`, so without this a later aggregate
// `resources/read` could not be routed. The write is best-effort and never
// blocks the response: the tool call already succeeded, and bookkeeping must not
// turn that into a failure.
func (h *Handler) rememberLinkedResources(user *contracts.UserContext, serverID string, result any, scope string) {
	uris := contracts.LinkedResourceUris(result)
	if len(uris) == 0 {
		return
	}
	entries := make([]contracts.LearnedResourceEntry, 0, len(uris))
	for _, uri := range uris {
		entries = append(entries, contracts.LearnedResourceEntry{
			Key:      contracts.LearnedResourceKey(user, uri, scope),
			ServerID: serverID,
			TTLMS:    int64(contracts.LearnedResourceDefaultTTL / time.Millisecond),
		})
	}
	// The local layer is applied synchronously by the layered store, so the very
	// next read on this replica resolves; the shared push is best-effort.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.learned.Remember(ctx, entries); err != nil {
		slog.Warn("learned-resource push failed", "server", serverID, "error", err)
	}
}

func (h *Handler) handleResourcesList(w http.ResponseWriter, req *jsonRPCRequest, user *contracts.UserContext, requestID, serverID string, started time.Time) {
	servers := h.visibleServers(user, serverID)
	resources := make([]map[string]any, 0)
	if h.publication != nil {
		h.writeResult(w, req.ID, map[string]any{"resources": []any{}})
		return
	}
	if err := capabilityRoutes(servers, resourceRouteKeys).validate("resource URI"); err != nil {
		h.writeError(w, -32602, err.Error(), req.ID)
		h.auditWrite(requestID, user, "resource.list", serverID, false, time.Since(started), err.Error())
		return
	}
	for _, snap := range servers {
		for _, res := range snap.Resources {
			resources = append(resources, downstreamDescriptor(res.Descriptor, res))
		}
	}
	if len(servers) > 1 {
		sort.SliceStable(resources, func(i, j int) bool {
			left, _ := resources[i]["uri"].(string)
			right, _ := resources[j]["uri"].(string)
			return left < right
		})
	}
	h.writeResult(w, req.ID, map[string]any{"resources": resources})
	h.auditWrite(requestID, user, "resource.list", serverID, true, time.Since(started), "")
}

func (h *Handler) handleResourceTemplatesList(w http.ResponseWriter, req *jsonRPCRequest, user *contracts.UserContext, requestID, serverID string, started time.Time) {
	templates := make([]map[string]any, 0)
	if h.publication == nil {
		for _, server := range h.visibleServers(user, serverID) {
			for _, template := range server.ResourceTemplates {
				templates = append(templates, downstreamDescriptor(template.Descriptor, template))
			}
		}
	}
	sort.SliceStable(templates, func(i, j int) bool {
		left, _ := templates[i]["uriTemplate"].(string)
		right, _ := templates[j]["uriTemplate"].(string)
		return left < right
	})
	h.writeResult(w, req.ID, map[string]any{"resourceTemplates": templates})
	h.auditWrite(requestID, user, "resource.templates.list", serverID, true, time.Since(started), "")
}

func (h *Handler) handleResourcesRead(w http.ResponseWriter, httpReq *http.Request, req *jsonRPCRequest, user *contracts.UserContext, requestID, serverID string, started time.Time) {
	params, _ := req.Params.(map[string]any)
	uri, _ := params["uri"].(string)

	entry, routeErr := h.resolveResourceOwner(user, serverID, uri)
	if routeErr != nil {
		h.writeError(w, -32602, routeErr.Error(), req.ID)
		h.auditWrite(requestID, user, "resource.read", uri, false, time.Since(started), routeErr.Error())
		return
	}
	if entry == nil {
		h.writeError(w, -32602, fmt.Sprintf("Unknown resource URI: %s", uri), req.ID)
		h.auditWrite(requestID, user, "resource.read", uri, false, time.Since(started), "unknown resource")
		return
	}

	// Reading a resource is executing against a downstream server, so it needs
	// the same `call` grant tools/call needs. Node enforces this for every
	// forwarding path through one `forward()` helper; a discover-only caller
	// must not be able to read a resource or fetch a prompt.
	if !h.authorizeCall(w, req, user, entry.ID, uri, "resource.read", requestID, started) {
		return
	}

	ctx, cancel := context.WithTimeout(httpReq.Context(), 30*time.Second)
	defer cancel()

	result, err := h.registry.RawRequest(ctx, entry.ID, "", "resources/read", mcpmeta.DownstreamParams(params, user, requestID), req.ID)
	if err != nil {
		h.writeError(w, -32603, err.Error(), req.ID)
		h.auditWrite(requestID, user, "resource.read", uri, false, time.Since(started), err.Error())
		return
	}
	h.writeResult(w, req.ID, result)
	h.auditWrite(requestID, user, "resource.read", uri, true, time.Since(started), "")
}

// resolveResourceOwner finds the server that owns a resource URI.
//
// Declared and learned exact owners are combined and deduplicated by server.
// An exact miss may fall back to a versioned App's base URI.
//
//  1. a declared resource of a visible server (listed resources and App
//     resources published through tool metadata);
//  2. a server this identity was *learned* to own the URI from an earlier tool
//     result — a generated file never appears in resources/list;
//  3. for an App URI, the same server by its base URI, because MCP Apps version
//     the URI with `?build=<hash>` and a host may hold any build.
//
// Ambiguity is an error rather than a guess: Platform does not rename or invent
// routes, and silently picking one of several owners would serve another
// server's content.
func (h *Handler) resolveResourceOwner(user *contracts.UserContext, filterServerID, uri string) (*registry.ServerSnapshot, error) {
	if h.publication != nil {
		return h.publicationResourceOwner(user, uri), nil
	}

	owners := make([]string, 0, 2)
	if h.learned != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		learned, err := h.learned.Owners(ctx, contracts.LearnedResourceKey(user, uri, ""))
		if err != nil {
			slog.Warn("learned-resource lookup failed", "error", err)
		}
		owners = append(owners, learned...)
	}

	visible := h.visibleServers(user, filterServerID)
	routes := capabilityRoutes(visible, resourceRouteKeys)
	matched := map[string]bool{}
	for _, server := range routes[uri] {
		matched[server.ID] = true
	}
	for _, id := range owners {
		matched[id] = true
	}
	var candidates []registry.ServerSnapshot
	for _, server := range visible {
		if matched[server.ID] {
			candidates = append(candidates, server)
		}
	}
	// Only an exact miss may fall back to another version of an App URI.
	if len(candidates) == 0 {
		for _, server := range visible {
			for _, resource := range server.ResourceTemplates {
				template, err := uritemplate.New(resource.URITemplate)
				if err == nil && template.Match(uri) != nil {
					candidates = append(candidates, server)
					break
				}
			}
		}
	}
	if len(candidates) == 0 {
		base := contracts.AppBaseURI(uri)
		if base != uri {
			for _, server := range visible {
				if declaresAppBaseURI(&server, base) {
					candidates = append(candidates, server)
				}
			}
		}
	}
	return (routeOwners{uri: candidates}).resolve(uri, "resource URI")
}

// declaresAppBaseURI reports whether a server publishes any build of an App URI.
//
// MCP Apps version their HTML resource URI with `?build=<hash>`, and ownership
// does not depend on that hash: the host may hold any build, and a sibling
// replica may have connected at a different time. Comparing the *base* of each
// declared URI is what makes an exact miss resolve (mirrors `appBaseResources`
// in gateway.ts).
func declaresAppBaseURI(snapshot *registry.ServerSnapshot, base string) bool {
	for _, tool := range snapshot.Tools {
		for _, candidate := range contracts.AppResourceURIs(tool.Meta) {
			if contracts.AppBaseURI(candidate) == base {
				return true
			}
		}
	}
	return false
}
