package adminapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/authorization"
	"github.com/mcp-platform/manager/internal/control"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	"github.com/mcp-platform/manager/internal/toolpublication"
)

type managementGrantKey struct{}

func withManagementGrant(ctx context.Context, grant *authorization.Grant) context.Context {
	return context.WithValue(ctx, managementGrantKey{}, grant)
}

func managementGrant(r *http.Request) *authorization.Grant {
	grant, _ := r.Context().Value(managementGrantKey{}).(*authorization.Grant)
	return grant
}

// Console access is admitted by server, before reaching these handlers. Only
// calls from the model MCP adapter carry a restricted authorization scope.
func (api *API) hasAllMCPAccess(r *http.Request) bool { return managementGrant(r) == nil }

func (api *API) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	if api.hasAllMCPAccess(r) {
		return true
	}
	apiError(w, http.StatusForbidden, "This operation is only available through the Console management entrypoint")
	return false
}

func (api *API) allowsMCP(r *http.Request, id string) bool {
	grant := managementGrant(r)
	return grant == nil || grant.AllowsMCP(id)
}

func (api *API) requireMCP(w http.ResponseWriter, r *http.Request, id string) bool {
	if api.allowsMCP(r, id) {
		return true
	}
	apiError(w, http.StatusForbidden, "MCP is outside the authorization code scope")
	return false
}

// A nil scope belongs to the trusted Console. For a model, a route is allowed
// only when every current MCP claiming it is within the code's scope.
type serverScope map[string]bool

func (s serverScope) allows(id string) bool { return s == nil || s[id] }

func indexServerSnapshots(snapshots []mcpstate.ServerSnapshot) map[string]*mcpstate.ServerSnapshot {
	byID := make(map[string]*mcpstate.ServerSnapshot, len(snapshots))
	for i := range snapshots {
		byID[snapshots[i].ID] = &snapshots[i]
	}
	return byID
}

func (api *API) serverScope(ctx context.Context, grant *authorization.Grant, registered map[string]*mcpstate.ServerSnapshot, entries []contracts.McpServiceCatalogEntry) (serverScope, error) {
	if grant == nil {
		return nil, nil
	}
	scope := serverScope{}
	if api.plane == nil {
		return scope, nil
	}
	claim := func(serverID, mcpID string) {
		if allowed, seen := scope[serverID]; !seen || allowed {
			scope[serverID] = grant.AllowsMCP(mcpID)
		}
	}
	if registered == nil && api.plane.Registry() != nil {
		registered = indexServerSnapshots(api.plane.Registry().List())
	}
	sources, err := api.declaredSources(ctx, func(id string, expected contracts.McpServerConfig) bool {
		live := registered[id]
		return live != nil && marketSameTarget(live.Config, expected)
	})
	if err != nil {
		return nil, err
	}
	confirmed := map[string]bool{}
	for _, source := range sources {
		for _, id := range source.ServiceIDs {
			claim(id, source.Origin.McpID)
		}
		for _, id := range source.ConfirmedServiceIDs {
			confirmed[id] = true
		}
	}
	for id, live := range registered {
		if live != nil && !confirmed[id] {
			// A declaration alone cannot vouch for a different registered
			// target at the same ID. Require access to the live ID as well.
			claim(id, id)
		}
	}
	if entries == nil && api.plane.ServiceCatalog() != nil {
		entries = api.plane.ServiceCatalog().List()
	}
	for _, entry := range entries {
		if _, current := scope[entry.ID]; !current {
			continue // stale catalog data alone cannot confer access
		}
		for _, origin := range entry.Origins {
			owner := origin.McpID
			if owner == "" {
				switch origin.Type {
				case "external", "local":
					owner = entry.ID
				case "repository", "deployment":
					// Missing source identity must not authorize an alias.
				default:
					continue
				}
			}
			claim(entry.ID, owner)
		}
	}
	return scope, nil
}

// Resolve tools from the same snapshots whose route ownership was authorized.
// Looking them up again by ID would allow a replacement target to supply tools.
func (api *API) authorizeManagementPublication(ctx context.Context, grant *authorization.Grant, publication contracts.ToolPublication) (toolpublication.ServerLookup, error) {
	if grant == nil || !grant.AllowsPermission(authorization.PermissionPublish) {
		return nil, errors.New("authorization code does not permit publish")
	}
	registered := map[string]*mcpstate.ServerSnapshot{}
	for _, draft := range publication.Draft {
		id := draft.SourceServerID
		if _, seen := registered[id]; !seen {
			registered[id], _ = api.plane.GetServerRaw(id)
		}
	}
	scope, err := api.serverScope(ctx, grant, registered, nil)
	if err != nil {
		return nil, err
	}
	for id := range registered {
		if !scope.allows(id) {
			return nil, errors.New("publication contains an MCP outside this authorization code's scope")
		}
	}
	return func(id string) (*toolpublication.SourceSnapshot, bool) {
		return control.SnapshotForPublication(registered[id])
	}, nil
}
