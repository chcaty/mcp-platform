package adminapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/market"
)

func (api *API) apiMarketplace(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) || !api.requireAdmin(w, r) {
		return
	}
	query, err := market.ParseQuery(r.URL.Query())
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	entries, err := api.marketEntries(r.Context())
	if err != nil {
		apiError(w, http.StatusServiceUnavailable, "Marketplace sources are temporarily unavailable")
		return
	}
	apiWriteJSON(w, http.StatusOK, market.List(entries, query))
}

func (api *API) apiMarketplaceEntry(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) || !api.requireAdmin(w, r) {
		return
	}
	id := r.PathValue("id")
	if market.ValidateKey(id) != nil {
		apiError(w, http.StatusNotFound, "Unknown marketplace entry")
		return
	}
	entries, err := api.marketEntries(r.Context())
	if err != nil {
		apiError(w, http.StatusServiceUnavailable, "Marketplace sources are temporarily unavailable")
		return
	}
	for _, entry := range entries {
		if entry.ID == id {
			apiWriteJSON(w, http.StatusOK, entry)
			return
		}
	}
	apiError(w, http.StatusNotFound, "Unknown marketplace entry")
}

// marketEntries reads authoritative source state and current observations. It
// never syncs a repository, starts a service, or persists a second catalog.
func (api *API) marketEntries(ctx context.Context) ([]contracts.MarketEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if api.plane == nil {
		return []contracts.MarketEntry{}, nil
	}
	deployments := []contracts.Deployment{}
	if manager := api.plane.Deployments(); manager != nil {
		var err error
		deployments, err = manager.List(ctx)
		if err != nil {
			return nil, errors.New("deployment directory unavailable")
		}
	}
	sources := api.marketRuntimeSources(deployments)
	if catalog := api.plane.Catalog(); catalog != nil {
		entries, err := catalog.Entries(ctx)
		if err != nil {
			return nil, errors.New("repository directory unavailable")
		}
		for _, entry := range entries {
			for _, mcp := range entry.Mcps {
				ids := []string{mcp.ID}
				if len(mcp.Endpoints) > 0 {
					ids = []string{}
					for _, endpoint := range mcp.Endpoints {
						ids = append(ids, endpoint.ID)
					}
				}
				sources = append(sources, market.Source{
					ID: mcp.ID, Owner: entry.Spec.ID, DisplayName: mcp.DisplayName, Metadata: mcp.Metadata, ServiceIDs: ids,
					Origin: contracts.MarketOrigin{Type: "repository", RepoID: entry.Spec.ID, McpID: mcp.ID, Subdir: marketSubdir(mcp.Subdir), Commit: mcp.Commit},
				})
			}
		}
	}
	api.confirmMarketCatalogRoutes(sources)
	if versions := api.plane.Releases(); versions != nil {
		records, err := versions.ListAll(ctx)
		if err != nil {
			return nil, errors.New("release directory unavailable")
		}
		for _, record := range records {
			sources = append(sources, market.Source{ID: record.McpID, Owner: record.RepoID, DisplayName: record.McpID, Metadata: record.Metadata, Origin: contracts.MarketOrigin{Type: "release", RepoID: record.RepoID, McpID: record.McpID}})
		}
	}
	return market.Build(sources, api.marketObservations()), nil
}
