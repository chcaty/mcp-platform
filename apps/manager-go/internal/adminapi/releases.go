package adminapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/control"
	"github.com/mcp-platform/manager/internal/market"
	"github.com/mcp-platform/manager/internal/release"
)

func (api *API) apiReleaseCheck(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) || !api.requireAdmin(w, r) {
		return
	}
	entryID := r.PathValue("id")
	if market.ValidateKey(entryID) != nil {
		apiError(w, http.StatusNotFound, "Unknown marketplace entry")
		return
	}
	body, ok := api.apiReadBodyOrFail(w, r)
	if !ok {
		return
	}
	object := apiObjectBody(body)
	deploymentID, valid := apiStringField(object, "deploymentId")
	if !valid || strings.TrimSpace(deploymentID) == "" || !releaseOnlyFields(object, "deploymentId") {
		apiError(w, http.StatusBadRequest, "deploymentId is required")
		return
	}
	if api.plane == nil {
		apiError(w, http.StatusServiceUnavailable, "Release checks are not configured")
		return
	}
	candidate, _, err := api.plane.CheckMarketRelease(r.Context(), entryID, deploymentID)
	if err != nil {
		api.releaseError(w, err)
		return
	}
	apiWriteJSON(w, http.StatusOK, candidate)
}

func (api *API) apiReleases(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet, http.MethodPost) || !api.requireAdmin(w, r) {
		return
	}
	entryID := r.PathValue("id")
	if market.ValidateKey(entryID) != nil {
		apiError(w, http.StatusNotFound, "Unknown marketplace entry")
		return
	}
	if api.plane == nil || api.plane.Releases() == nil {
		apiError(w, http.StatusServiceUnavailable, "Release history is not configured")
		return
	}
	if r.Method == http.MethodGet {
		api.apiListReleases(w, r, entryID)
		return
	}
	body, ok := api.apiReadBodyOrFail(w, r)
	if !ok {
		return
	}
	object := apiObjectBody(body)
	deploymentID, hasDeployment := apiStringField(object, "deploymentId")
	version, hasVersion := apiStringField(object, "version")
	fingerprint, hasFingerprint := apiStringField(object, "fingerprint")
	notes, _ := apiStringField(object, "notes")
	_, hasNotes := object["notes"]
	_, notesOK := object["notes"].(string)
	acknowledgeWarnings, ackOK := object["acknowledgeWarnings"].(bool)
	_, hasAck := object["acknowledgeWarnings"]
	if !hasDeployment || deploymentID == "" || !hasVersion || version == "" || !hasFingerprint || len(fingerprint) != 64 || hasNotes && !notesOK || hasAck && !ackOK || !releaseOnlyFields(object, "deploymentId", "version", "notes", "fingerprint", "acknowledgeWarnings") {
		apiError(w, http.StatusBadRequest, "deploymentId, version and fingerprint are required; optional fields must use their declared types")
		return
	}
	if err := release.ValidatePublicationInput(version, notes); err != nil {
		api.releaseError(w, err)
		return
	}
	candidate, artifact, err := api.plane.CheckMarketRelease(r.Context(), entryID, deploymentID)
	if err != nil {
		api.releaseError(w, err)
		return
	}
	if err = control.ReleaseCandidateFingerprint(candidate, fingerprint); err != nil {
		api.releaseError(w, err)
		return
	}
	if candidate.Quality.Status == contracts.MarketQualityWarning && !acknowledgeWarnings {
		apiError(w, http.StatusConflict, "检查存在建议，请查看并明确确认后再发布")
		return
	}
	record := release.Record{MarketRelease: contracts.MarketRelease{EntryID: entryID, RepoID: artifact.RepoID, McpID: artifact.McpID, Version: version, Notes: notes,
		Commit: artifact.Commit, SourceRevision: artifact.SourceRevision, ImageRepository: artifact.ImageRepository, Tag: artifact.Tag, Digest: artifact.Digest, BuildID: artifact.ID, DeploymentID: deploymentID, Metadata: contracts.CloneMCPMetadata(artifact.Manifest.Metadata), Quality: candidate.Quality}, Manifest: artifact.Manifest}
	published, err := api.plane.Releases().Publish(r.Context(), record)
	if err != nil {
		api.releaseError(w, err)
		return
	}
	api.apiAuditWrite(r.Context(), r, apiAuditEntry{Action: "release.publish", ServerID: published.McpID, Target: published.ID})
	apiWriteJSON(w, http.StatusCreated, published)
}

func (api *API) apiListReleases(w http.ResponseWriter, r *http.Request, entryID string) {
	values := r.URL.Query()
	query, err := market.ParseQuery(values)
	if err != nil || values.Has("q") || values.Has("category") || values.Has("source") {
		apiError(w, http.StatusBadRequest, "Release history supports valid offset and limit parameters")
		return
	}
	items, err := api.plane.Releases().List(r.Context(), entryID)
	if err != nil {
		api.releaseError(w, err)
		return
	}
	result := contracts.MarketReleaseList{Items: []contracts.MarketRelease{}, Total: len(items), Offset: query.Offset, Limit: query.Limit}
	if query.Offset < len(items) {
		result.Items = items[query.Offset:min(len(items), query.Offset+query.Limit)]
	}
	apiWriteJSON(w, http.StatusOK, result)
}

func (api *API) apiReleaseWithdraw(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) || !api.requireAdmin(w, r) {
		return
	}
	entryID, id := r.PathValue("id"), r.PathValue("releaseId")
	if market.ValidateKey(entryID) != nil {
		apiError(w, http.StatusNotFound, "Unknown marketplace entry")
		return
	}
	if api.plane == nil || api.plane.Releases() == nil {
		apiError(w, http.StatusServiceUnavailable, "Release history is not configured")
		return
	}
	body, ok := api.apiReadBodyOrFail(w, r)
	if !ok {
		return
	}
	object := apiObjectBody(body)
	revision, revisionOK := object["expectedRevision"].(float64)
	reason, reasonOK := apiStringField(object, "reason")
	if !revisionOK || revision < 1 || revision > 1_000_000 || revision != float64(int(revision)) || !reasonOK || strings.TrimSpace(reason) == "" || !releaseOnlyFields(object, "expectedRevision", "reason") {
		apiError(w, http.StatusBadRequest, "expectedRevision and a nonempty reason are required")
		return
	}
	updated, err := api.plane.Releases().Withdraw(r.Context(), entryID, id, int(revision), reason)
	if err != nil {
		api.releaseError(w, err)
		return
	}
	api.apiAuditWrite(r.Context(), r, apiAuditEntry{Action: "release.withdraw", ServerID: updated.McpID, Target: updated.ID})
	apiWriteJSON(w, http.StatusOK, updated)
}

func (api *API) releaseError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, control.ErrReleaseCandidateChanged), errors.Is(err, release.ErrConflict), errors.Is(err, release.ErrWithdrawn):
		apiError(w, http.StatusConflict, "发行版本或检查证据已变化，请刷新后重新确认")
	case errors.Is(err, release.ErrNotFound):
		apiError(w, http.StatusNotFound, "Unknown marketplace release")
	case errors.Is(err, release.ErrValidation):
		apiError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, release.ErrUnavailable):
		apiError(w, http.StatusServiceUnavailable, "Release history is temporarily unavailable")
	case errors.Is(err, control.ErrReleaseCandidateInvalid):
		apiError(w, http.StatusConflict, "发行候选或质量检查不可用，请确认健康实例和成功构建后重试")
	default:
		apiError(w, http.StatusServiceUnavailable, "Release history is temporarily unavailable")
	}
}

func releaseOnlyFields(object map[string]any, allowed ...string) bool {
	for field := range object {
		found := false
		for _, candidate := range allowed {
			if field == candidate {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
