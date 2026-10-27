package control

import (
	"net/http"
	"sort"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/build"
)

type apiRepositoryService struct {
	McpID                 string             `json:"mcpId"`
	BuildSourceState      string             `json:"buildSourceState"`
	DeploymentSourceState string             `json:"deploymentSourceState"`
	LatestBuild           *apiBuildView      `json:"latestBuild,omitempty"`
	CurrentBuild          *apiBuildView      `json:"currentBuild,omitempty"`
	DeployedBuild         *apiBuildView      `json:"deployedBuild,omitempty"`
	Deployment            *apiDeploymentView `json:"deployment,omitempty"`
}

type apiRepositoryRuntime struct {
	RepoID          string                      `json:"repoId"`
	SourceCommit    string                      `json:"sourceCommit,omitempty"`
	BuildCount      int                         `json:"buildCount"`
	DeploymentCount int                         `json:"deploymentCount"`
	HasActiveJobs   bool                        `json:"hasActiveJobs"`
	Services        []apiRepositoryService      `json:"services"`
	Summary         apiRepositoryRuntimeSummary `json:"summary"`
}

type apiRepositoryRuntimeSummary struct {
	CurrentBuilds       int `json:"currentBuilds"`
	CurrentDeployments  int `json:"currentDeployments"`
	OutdatedDeployments int `json:"outdatedDeployments"`
	UnknownDeployments  int `json:"unknownDeployments"`
}

func (api *ControlAPI) apiRepositoryRuntime(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) || api.apiGate(w, capabilityRepositories) {
		return
	}
	catalog, builds, deployments := api.plane.Catalog(), api.plane.Builds(), api.plane.Deployments()
	if catalog == nil || builds == nil || deployments == nil {
		api.apiSubsystemUnavailable(w, "Repository runtime")
		return
	}
	ctx := r.Context()
	repoID := r.PathValue("id")
	repository, err := catalog.Get(ctx, repoID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if repository == nil || !api.scopeRepositoryView(r, repository) {
		apiError(w, http.StatusNotFound, "Unknown repository")
		return
	}
	allow := func(id string) bool { return api.allowsMCP(r, id) }
	instances, err := deployments.RepositorySummary(ctx, repoID, allow)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	selected := make([]contracts.Deployment, 0, len(instances.Latest))
	for id, latest := range instances.Latest {
		if running, ok := instances.Running[id]; ok {
			latest = running
		}
		selected = append(selected, latest)
	}
	var mcps []contracts.CatalogMcp
	if repository.Checkout != nil {
		mcps = repository.Checkout.Mcps
	}
	jobs, err := builds.RepositorySummary(ctx, repoID, mcps, selected, allow)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	view := apiRepositoryRuntime{RepoID: repoID, BuildCount: jobs.Count, DeploymentCount: instances.Count, HasActiveJobs: jobs.Active || instances.Active, Services: make([]apiRepositoryService, 0, len(mcps))}
	if pipelines := api.plane.Pipelines(); pipelines != nil {
		active, err := pipelines.HasActive(ctx, repoID, allow)
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		view.HasActiveJobs = view.HasActiveJobs || active
	}
	if repository.Checkout != nil {
		view.SourceCommit = repository.Checkout.Commit
	}
	for _, mcp := range mcps {
		service := apiRepositoryService{McpID: mcp.ID, BuildSourceState: "unknown", DeploymentSourceState: "unknown"}
		if latest, ok := jobs.Latest[mcp.ID]; ok {
			job := api.buildView(r, latest)
			service.LatestBuild = &job
			service.BuildSourceState = build.CompareSource(&mcp, &latest)
		}
		if current, ok := jobs.Current[mcp.ID]; ok {
			job := api.buildView(r, current)
			service.CurrentBuild = &job
			view.Summary.CurrentBuilds++
		}
		deployment, found := instances.Running[mcp.ID]
		running := found
		if !found {
			deployment, found = instances.Latest[mcp.ID]
		}
		if found {
			instance := api.deploymentView(r, deployment)
			service.Deployment = &instance
			if artifact, ok := jobs.Deployed[deployment.ID]; ok {
				job := api.buildView(r, artifact)
				service.DeployedBuild = &job
				service.DeploymentSourceState = build.CompareSource(&mcp, &artifact)
			}
			if running {
				switch service.DeploymentSourceState {
				case "current":
					view.Summary.CurrentDeployments++
				case "outdated":
					view.Summary.OutdatedDeployments++
				default:
					view.Summary.UnknownDeployments++
				}
			}
		}
		view.Services = append(view.Services, service)
	}
	sort.Slice(view.Services, func(i, j int) bool { return view.Services[i].McpID < view.Services[j].McpID })
	apiWriteJSON(w, http.StatusOK, view)
}
