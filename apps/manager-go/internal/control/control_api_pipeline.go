package control

import (
	"net/http"
	"strings"

	"github.com/mcp-platform/contracts"
	mcpmanifest "github.com/mcp-platform/manager/internal/manifest"
	"github.com/mcp-platform/manager/internal/pipeline"
	"github.com/mcp-platform/manager/internal/platform"
	"github.com/mcp-platform/manager/internal/runtime"
)

// --- Pipelines ------------------------------------------------------------

// apiPipelines answers GET and POST /api/pipelines.
func (api *ControlAPI) apiPipelines(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	if api.apiGate(w, capabilityPipelines) {
		return
	}
	manager := api.plane.Pipelines()
	if manager == nil {
		api.apiSubsystemUnavailable(w, "Pipeline manager")
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodGet {
		pipelines, err := manager.List(ctx)
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		filtered := make([]contracts.Pipeline, 0, len(pipelines))
		for _, p := range pipelines {
			if api.allowsMCP(r, p.McpID) {
				filtered = append(filtered, p)
			}
		}
		apiWriteJSON(w, http.StatusOK, filtered)
		return
	}
	body, ok := api.apiReadBodyOrFail(w, r)
	if !ok {
		return
	}
	object := apiObjectBody(body)
	repoID, repoOK := apiStringField(object, "repoId")
	mcpID, mcpOK := apiStringField(object, "mcpId")
	if !repoOK || !mcpOK {
		apiError(w, http.StatusBadRequest, "repoId and mcpId are required")
		return
	}
	if !api.requireMCP(w, r, mcpID) {
		return
	}
	ref := ""
	if value, present := object["ref"]; present {
		var ok bool
		ref, ok = value.(string)
		if !ok || !apiFullCommitPattern.MatchString(ref) {
			apiError(w, http.StatusBadRequest, "ref must be a full Git commit hash")
			return
		}
	}
	preset, ok := apiPipIndexPreset(object)
	if !ok {
		apiError(w, http.StatusBadRequest, "pipIndexPreset must be a supported PyPI source")
		return
	}
	deployID := ""
	if value, isString := apiStringField(object, "id"); isString && strings.TrimSpace(value) != "" {
		deployID = strings.TrimSpace(value)
	}
	if deployID != "" && !apiDeploymentIDPattern.MatchString(deployID) {
		apiError(w, http.StatusBadRequest, `Invalid deployment id "`+deployID+`"`)
		return
	}
	targetID := deployID
	if targetID == "" {
		targetID = mcpID
	}
	if deployments := api.plane.Deployments(); deployments != nil {
		existing, err := deployments.Get(ctx, targetID)
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if existing != nil && !api.requireMCP(w, r, existing.McpID) {
			return
		}
	}
	resources, resourceError := apiNormalizeDockerResources(object["resources"])
	if resourceError != "" {
		apiError(w, http.StatusBadRequest, resourceError)
		return
	}
	rawOverrides, overridesPresent := object["envOverrides"]
	envOverrides, envError := runtime.NormalizeEnvOverridesField(rawOverrides, !overridesPresent)
	if envError != "" {
		apiError(w, http.StatusBadRequest, envError)
		return
	}
	volumeSizes, volumeError := mcpmanifest.NormalizeVolumeSizes(object["volumeSizes"])
	if volumeError != "" {
		apiError(w, http.StatusBadRequest, volumeError)
		return
	}
	if !api.requireDeploymentSecretScope(w, r, repoID, mcpID, targetID, envOverrides) {
		return
	}
	pipeline, err := manager.Trigger(ctx, pipeline.TriggerOptions{
		RepoID:         repoID,
		McpID:          mcpID,
		Ref:            ref,
		PipIndexPreset: preset,
		DeployID:       deployID,
		Resources:      resources,
		EnvOverrides:   envOverrides,
		VolumeSizes:    volumeSizes,
	})
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	target := repoID + "/" + mcpID
	if deployID != "" {
		target += ">" + deployID
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "pipeline.start", ServerID: mcpID, Target: target})
	apiWriteJSON(w, http.StatusOK, pipeline)
}

// apiPipeline answers GET /api/pipelines/:id.
func (api *ControlAPI) apiPipeline(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
		return // wrong method: the 405 and its Allow header are written
	}
	if api.apiGate(w, capabilityPipelines) {
		return
	}
	manager := api.plane.Pipelines()
	if manager == nil {
		api.apiSubsystemUnavailable(w, "Pipeline manager")
		return
	}
	pipeline, err := manager.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if pipeline == nil {
		apiError(w, http.StatusNotFound, "Unknown pipeline")
		return
	}
	if !api.requireMCP(w, r, pipeline.McpID) {
		return
	}
	apiWriteJSON(w, http.StatusOK, pipeline)
}

// apiPipelineRetry answers POST /api/pipelines/:id/retry.
func (api *ControlAPI) apiPipelineRetry(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	if api.apiGate(w, capabilityPipelines) {
		return
	}
	manager := api.plane.Pipelines()
	if manager == nil {
		api.apiSubsystemUnavailable(w, "Pipeline manager")
		return
	}
	ctx := r.Context()
	existing, err := manager.Get(ctx, r.PathValue("id"))
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing == nil {
		apiError(w, http.StatusNotFound, "Unknown pipeline")
		return
	}
	if !api.requireMCP(w, r, existing.McpID) {
		return
	}
	targetID := existing.DeployID
	if targetID == "" {
		targetID = existing.McpID
	}
	if !api.requireDeploymentSecretScope(w, r, existing.RepoID, existing.McpID, targetID, existing.EnvOverrides) {
		return
	}
	pipeline, err := manager.Retry(ctx, r.PathValue("id"))
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if pipeline == nil {
		apiError(w, http.StatusNotFound, "Unknown pipeline")
		return
	}
	target := pipeline.RepoID + "/" + pipeline.McpID
	if pipeline.Tag != "" {
		target += "@" + pipeline.Tag
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "pipeline.retry", ServerID: pipeline.McpID, Target: target})
	apiWriteJSON(w, http.StatusOK, pipeline)
}

// apiDecodeInto re-decodes an already parsed JSON value into a typed target,
// which is how the Go API reuses the strict request decoding for the
// repository spec body. The conversion itself lives in platform so every caller
// shares one implementation.
func apiDecodeInto(value any, target any) error {
	return platform.DecodeInto(value, target)
}

// apiErrorMessage is a plain error wrapper for a message that arrived as a string.
type apiErrorMessage string

// Error implements error.
func (e apiErrorMessage) Error() string { return string(e) }
