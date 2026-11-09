// Package lifecycle defines the state rules shared by job commands and read
// models. Authorization and request validation remain at the API boundary.
package lifecycle

import "github.com/mcp-platform/contracts"

func availability(allowed bool, reason string) contracts.ActionAvailability {
	if allowed {
		return contracts.ActionAvailability{Allowed: true}
	}
	return contracts.ActionAvailability{Reason: reason}
}

func BuildActions(job contracts.BuildJob) contracts.BuildActions {
	deploy := availability(job.Phase == contracts.BuildDone, "build_incomplete")
	if deploy.Allowed && (job.ImageRepository == "" || job.Tag == "") {
		deploy = availability(false, "image_unavailable")
	}
	return contracts.BuildActions{
		Cancel: availability(job.Phase == contracts.BuildQueued || job.Phase == contracts.BuildCloning || job.Phase == contracts.BuildBuilding || job.Phase == contracts.BuildPushing, "build_not_cancelable"),
		Retry:  availability(job.Phase == contracts.BuildFailed || job.Phase == contracts.BuildCanceled, "build_not_retryable"),
		Deploy: deploy,
	}
}

func PipelineActions(job contracts.Pipeline) contracts.PipelineActions {
	return contracts.PipelineActions{
		Retry:  availability(job.Phase == contracts.PipelineFailed || job.Phase == contracts.PipelineCanceled, "pipeline_not_retryable"),
		Cancel: availability(job.Phase == contracts.PipelineQueued || job.Phase == contracts.PipelineBuilding || job.Phase == contracts.PipelineCanceling && job.Error != "", "pipeline_not_cancelable"),
	}
}

func DeploymentActions(deployment contracts.Deployment) contracts.DeploymentActions {
	active := deployment.State == contracts.DeploymentStarting || deployment.State == contracts.DeploymentHealthy ||
		deployment.State == contracts.DeploymentUnhealthy || deployment.State == contracts.DeploymentError
	retry := availability(deployment.State == contracts.DeploymentError || deployment.State == contracts.DeploymentUnhealthy, "deployment_not_retryable")
	if retry.Allowed && (deployment.Image == "" || deployment.Runtime == nil) {
		retry = availability(false, "runtime_unavailable")
	}
	rollback := availability(active && deployment.State != contracts.DeploymentStarting, "deployment_not_ready")
	if rollback.Allowed {
		previous := deployment.PreviousRevision
		valid := HasLegacyRollback(deployment) && deployment.Runtime != nil
		if previous != nil {
			// Never fall back to a legacy image after rejecting a foreign or
			// incomplete revision. It is an authorization boundary.
			valid = previous.RepoID == deployment.RepoID && previous.McpID == deployment.McpID && previous.Image != "" && previous.Runtime != nil
		}
		rollback = availability(valid, "rollback_unavailable")
	}
	return contracts.DeploymentActions{Retry: retry, Rollback: rollback, Remove: availability(active, "deployment_stopped")}
}

// HasLegacyRollback reports whether an image-only record names a different
// target. Older retries sometimes copied the current image into PreviousImage.
func HasLegacyRollback(deployment contracts.Deployment) bool {
	return deployment.PreviousImage != "" && deployment.PreviousImage != deployment.Image
}
