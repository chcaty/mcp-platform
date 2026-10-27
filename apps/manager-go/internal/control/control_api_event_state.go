package control

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/changes"
)

var errEventRepository = errors.New("Unknown repository")
var errEventsUnavailable = errors.New("Repository notifications are unavailable")

type apiRepositoryEvent struct {
	Revision  string   `json:"revision"`
	RepoID    string   `json:"repoId,omitempty"`
	Resources []string `json:"resources"`
}

type repositoryEventState struct {
	catalog, builds, deployments, pipelines changes.Revision
	directoryHash, repositoryHash           string
	revision                                string
}

func eventHash(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// Catalog commit versions are private wake-ups. Only hashes of the public,
// account-scoped projection participate in a browser-visible version.
func (api *ControlAPI) repositoryEventState(r *http.Request, repoID string, previous *repositoryEventState) (repositoryEventState, error) {
	var state repositoryEventState
	catalog := api.plane.Catalog()
	if catalog == nil {
		return state, errEventsUnavailable
	}
	state.catalog = catalog.Watch()
	if !state.catalog.Available {
		return state, errEventsUnavailable
	}
	if previous != nil && state.catalog.Value == previous.catalog.Value {
		state.directoryHash, state.repositoryHash = previous.directoryHash, previous.repositoryHash
	} else {
		views, err := catalog.List(r.Context())
		if err != nil {
			return state, err
		}
		visible := make([]contracts.CatalogEntryView, 0, len(views))
		found := repoID == ""
		for _, view := range views {
			if !api.scopeRepositoryView(r, &view) {
				continue
			}
			visible = append(visible, view)
			if view.Spec.ID == repoID {
				found = true
				state.repositoryHash, err = eventHash(view)
				if err != nil {
					return state, err
				}
			}
		}
		if !found {
			return state, errEventRepository
		}
		state.directoryHash, err = eventHash(visible)
		if err != nil {
			return state, err
		}
	}
	if repoID != "" {
		builds, deployments := api.plane.Builds(), api.plane.Deployments()
		if builds == nil || deployments == nil {
			return state, errEventsUnavailable
		}
		allow := func(id string) bool { return api.allowsMCP(r, id) }
		state.builds = builds.WatchRepository(repoID, allow)
		state.deployments = deployments.WatchRepository(repoID, allow)
		if !state.builds.Available || !state.deployments.Available {
			return state, errEventsUnavailable
		}
		if pipelines := api.plane.Pipelines(); pipelines != nil {
			state.pipelines = pipelines.WatchRepository(repoID, allow)
			if !state.pipelines.Available {
				return state, errEventsUnavailable
			}
		}
	}
	var err error
	state.revision, err = eventHash([]string{api.eventEpoch, state.directoryHash, state.repositoryHash, state.builds.Value, state.deployments.Value, state.pipelines.Value})
	return state, err
}

func (state repositoryEventState) resources(previous *repositoryEventState, repoID string) []string {
	selected := map[string]bool{}
	if previous == nil || state.directoryHash != previous.directoryHash {
		selected["repositories"] = true
	}
	if repoID != "" {
		if previous == nil || state.repositoryHash != previous.repositoryHash || state.pipelines.Value != previous.pipelines.Value {
			selected["runtime"] = true
		}
		if previous == nil || state.builds.Value != previous.builds.Value {
			selected["builds"], selected["runtime"] = true, true
		}
		if previous == nil || state.deployments.Value != previous.deployments.Value {
			selected["deployments"], selected["runtime"] = true, true
		}
	}
	resources := make([]string, 0, len(selected))
	for resource := range selected {
		resources = append(resources, resource)
	}
	sort.Strings(resources)
	return resources
}
