package control

import (
	"net/http"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/lifecycle"
)

// Views add request-scoped actions without persisting permissions in job state.
type apiBuildView struct {
	contracts.BuildJob
	Actions contracts.BuildActions `json:"actions"`
}

type apiDeploymentView struct {
	contracts.Deployment
	Actions contracts.DeploymentActions `json:"actions"`
}

type apiPipelineView struct {
	contracts.Pipeline
	Actions contracts.PipelineActions `json:"actions"`
}

func (api *ControlAPI) action(r *http.Request, mcpID string, capability bool, action contracts.ActionAvailability) contracts.ActionAvailability {
	if !api.allowsMCP(r, mcpID) {
		return contracts.ActionAvailability{Reason: "mcp_not_assigned"}
	}
	if !capability {
		return contracts.ActionAvailability{Reason: "capability_unavailable"}
	}
	return action
}

func (api *ControlAPI) buildView(r *http.Request, job contracts.BuildJob) apiBuildView {
	actions := lifecycle.BuildActions(job)
	caps := api.apiCapabilities()
	actions.Retry = api.action(r, job.McpID, caps.Builds && api.plane.Builds() != nil, actions.Retry)
	actions.Cancel = api.action(r, job.McpID, caps.Builds && api.plane.Builds() != nil, actions.Cancel)
	actions.Deploy = api.action(r, job.McpID, caps.Deployments && api.plane.Deployments() != nil, actions.Deploy)
	return apiBuildView{BuildJob: job, Actions: actions}
}

func (api *ControlAPI) buildViews(r *http.Request, jobs []contracts.BuildJob) []apiBuildView {
	views := make([]apiBuildView, 0, len(jobs))
	for _, job := range jobs {
		if api.allowsMCP(r, job.McpID) {
			views = append(views, api.buildView(r, job))
		}
	}
	return views
}

func (api *ControlAPI) deploymentView(r *http.Request, deployment contracts.Deployment) apiDeploymentView {
	actions := lifecycle.DeploymentActions(deployment)
	enabled := api.apiCapabilities().Deployments && api.plane.Deployments() != nil
	actions.Retry = api.action(r, deployment.McpID, enabled, actions.Retry)
	actions.Rollback = api.action(r, deployment.McpID, enabled, actions.Rollback)
	actions.Remove = api.action(r, deployment.McpID, enabled, actions.Remove)
	if actions.Rollback.Allowed && deployment.PreviousRevision != nil && !api.allowEnvSecrets(r, deployment.PreviousRevision.EnvOverrides, deployment.EnvOverrides) {
		actions.Rollback = contracts.ActionAvailability{Reason: "secret_scope_required"}
	}
	return apiDeploymentView{Deployment: deployment, Actions: actions}
}

func (api *ControlAPI) deploymentViews(r *http.Request, deployments []contracts.Deployment) []apiDeploymentView {
	views := make([]apiDeploymentView, 0, len(deployments))
	for _, deployment := range deployments {
		if api.allowsMCP(r, deployment.McpID) {
			views = append(views, api.deploymentView(r, deployment))
		}
	}
	return views
}

func (api *ControlAPI) pipelineView(r *http.Request, job contracts.Pipeline) apiPipelineView {
	actions := lifecycle.PipelineActions(job)
	actions.Retry = api.action(r, job.McpID, api.apiCapabilities().Pipelines && api.plane.Pipelines() != nil, actions.Retry)
	actions.Cancel = api.action(r, job.McpID, api.apiCapabilities().Pipelines && api.plane.Pipelines() != nil, actions.Cancel)
	return apiPipelineView{Pipeline: job, Actions: actions}
}

func (api *ControlAPI) pipelineViews(r *http.Request, jobs []contracts.Pipeline) []apiPipelineView {
	views := make([]apiPipelineView, 0, len(jobs))
	for _, job := range jobs {
		if api.allowsMCP(r, job.McpID) {
			views = append(views, api.pipelineView(r, job))
		}
	}
	return views
}
