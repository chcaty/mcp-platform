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
	"github.com/mcp-platform/gateway/internal/routetarget"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yosida95/uritemplate/v3"
)

// rememberLinkedResourcesFrom records the owner of every `resource_link` a tool
// result referenced.
//
// A generated file is commonly returned as a resource_link block and never
// appears in `resources/list`, so without this a later aggregate
// `resources/read` could not be routed. The bounded write is awaited for shared
// read-after-write, but cannot fail the successful tool call or outlive it.
func (h *Handler) rememberLinkedResourcesFrom(ctx context.Context, user *contracts.UserContext, owner contracts.LearnedResourceOwner, result any, scope string) {
	uris := contracts.LinkedResourceUris(result)
	if len(uris) == 0 || h.learned == nil {
		return
	}
	if len(uris) > contracts.LearnedResourceMaxPush {
		uris = uris[:contracts.LearnedResourceMaxPush]
	}
	entries := make([]contracts.LearnedResourceEntry, 0, len(uris))
	for _, uri := range uris {
		entries = append(entries, contracts.LearnedResourceEntry{
			Key:      contracts.LearnedResourceKey(user, uri, scope),
			ServerID: owner.ServerID,
			PodID:    owner.PodID,
			TargetID: owner.TargetID,
			TTLMS:    int64(contracts.LearnedResourceDefaultTTL / time.Millisecond),
		})
	}
	// The local layer is applied synchronously by the layered store, so the very
	// next read on this replica resolves; the shared push is best-effort.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := h.learned.Remember(ctx, entries); err != nil {
		slog.Warn("learned-resource push failed", "server", owner.ServerID, "error", err)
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
		h.auditWriteForServer(requestID, user, serverID, "resource.list", serverID, false, time.Since(started), err.Error())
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
	h.auditWriteForServer(requestID, user, serverID, "resource.list", serverID, true, time.Since(started), "")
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
	h.auditWriteForServer(requestID, user, serverID, "resource.templates.list", serverID, true, time.Since(started), "")
}

func (h *Handler) handleResourcesRead(w http.ResponseWriter, httpReq *http.Request, req *jsonRPCRequest, user *contracts.UserContext, requestID, serverID string, started time.Time) {
	params, _ := req.Params.(map[string]any)
	uri, _ := params["uri"].(string)

	route, routeErr := h.resolveResourceRoute(httpReq.Context(), user, serverID, uri)
	if routeErr != nil {
		h.writeError(w, -32602, routeErr.Error(), req.ID)
		h.auditWriteForServer(requestID, user, serverID, "resource.read", uri, false, time.Since(started), routeErr.Error())
		return
	}
	if route == nil {
		h.writeErrorData(w, int(mcp.CodeResourceNotFound), "Resource not found", req.ID, map[string]any{"uri": uri})
		h.auditWriteForServer(requestID, user, serverID, "resource.read", uri, false, time.Since(started), "unknown resource")
		return
	}
	entry := route.server

	// Reading a resource is executing against a downstream server, so it needs
	// the same `call` grant tools/call needs. Node enforces this for every
	// forwarding path through one `forward()` helper; a discover-only caller
	// must not be able to read a resource or fetch a prompt.
	if !h.authorizeCall(w, req, user, entry.ID, uri, "resource.read", requestID, started) {
		return
	}

	result, err := h.registry.RawRequestWith(httpReq.Context(), entry.ID, registry.RawRequestOptions{
		Method: "resources/read", Params: mcpmeta.DownstreamParams(params, user, requestID), ID: req.ID,
		PodID: route.owner.PodID, ExpectedTargetID: route.owner.TargetID,
	})
	if err != nil {
		h.writeDownstreamError(w, err, req.ID)
		h.auditWriteForServer(requestID, user, entry.ID, "resource.read", uri, false, time.Since(started), err.Error())
		return
	}
	h.writeResult(w, req.ID, result)
	h.auditWriteForServer(requestID, user, entry.ID, "resource.read", uri, true, time.Since(started), "")
}

type resourceRoute struct {
	server *registry.ServerSnapshot
	owner  contracts.LearnedResourceOwner
}

// resolveResourceRoute combines visible declarations and learned owners. A learned
// runtime binding pins the read to its producer even if the service has other pods.
func (h *Handler) resolveResourceRoute(ctx context.Context, user *contracts.UserContext, filterServerID, uri string) (*resourceRoute, error) {
	var owners []contracts.LearnedResourceOwner
	if h.learned != nil {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		learned, err := h.learned.Targets(ctx, contracts.LearnedResourceKey(user, uri, h.resourceScope()))
		if err != nil {
			slog.Warn("learned-resource lookup failed", "error", err)
		}
		owners = learned
	}
	server, err := h.resolveResourceServer(user, filterServerID, uri, owners)
	if server == nil || err != nil {
		return nil, err
	}
	route := &resourceRoute{server: server}
	var learned bool
	for _, owner := range owners {
		if owner.ServerID != server.ID {
			continue
		}
		learned = true
		if owner.TargetID == "" {
			continue
		}
		if route.owner.TargetID != "" {
			return nil, fmt.Errorf("ambiguous resource-producing runtimes for URI %s", uri)
		}
		route.owner = owner
	}
	if !learned || route.owner.TargetID != "" {
		return route, nil
	}
	// Older records identify only the server. Pin a single URL through dispatch
	// so a concurrent change to Pod routing cannot redirect this read.
	if len(server.Config.Pods) == 0 {
		route.owner.TargetID = routetarget.ID(server.Config.ToRouteServerEntry(), "", server.Config.CapabilityRevision)
		if route.owner.TargetID != "" {
			return route, nil
		}
	}
	// A replica can still serve a URI independently declared by this source.
	declared, err := h.resolveResourceServer(user, filterServerID, uri, nil)
	if err != nil || declared == nil || declared.ID != server.ID {
		return nil, fmt.Errorf("resource-producing runtime is unknown for URI %s", uri)
	}
	return route, nil
}

func (h *Handler) resolveResourceServer(user *contracts.UserContext, filterServerID, uri string, owners []contracts.LearnedResourceOwner) (*registry.ServerSnapshot, error) {
	if h.publication != nil {
		return h.publicationResourceOwner(user, uri, owners), nil
	}
	visible := h.visibleServers(user, filterServerID)
	routes := capabilityRoutes(visible, resourceRouteKeys)
	matched := map[string]bool{}
	for _, server := range routes[uri] {
		matched[server.ID] = true
	}
	for _, owner := range owners {
		matched[owner.ServerID] = true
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
