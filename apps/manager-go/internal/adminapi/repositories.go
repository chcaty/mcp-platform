package adminapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/mcp-platform/contracts"
	sourcecatalog "github.com/mcp-platform/manager/internal/source/catalog"
	"github.com/mcp-platform/manager/internal/source/sshkeys"
)

// --- Repositories ---------------------------------------------------------

// apiRepositoryView is the management view of one repository.
type apiRepositoryView struct {
	Spec     contracts.RepositorySpec      `json:"spec"`
	Checkout *contracts.RepositoryCheckout `json:"checkout,omitempty"`
}

// apiRepositories answers GET /api/repositories.
func (api *API) apiRepositories(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
		return // wrong method: the 405 and its Allow header are written
	}
	if api.apiGate(w, capabilityRepositories) {
		return
	}
	service := api.plane.Catalog()
	if service == nil {
		api.apiSubsystemUnavailable(w, "Repository catalog")
		return
	}
	views, err := service.List(r.Context())
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	filtered := make([]contracts.CatalogEntryView, 0, len(views))
	for _, view := range views {
		if api.scopeRepositoryView(r, &view) {
			filtered = append(filtered, view)
		}
	}
	apiWriteJSON(w, http.StatusOK, filtered)
}

func (api *API) scopeRepositoryView(r *http.Request, view *contracts.CatalogEntryView) bool {
	if api.hasAllMCPAccess(r) {
		return true
	}
	if view.Checkout == nil {
		return false
	}
	allowedPaths := map[string]bool{}
	mcps := make([]contracts.CatalogMcp, 0, len(view.Checkout.Mcps))
	for _, mcp := range view.Checkout.Mcps {
		if api.allowsMCP(r, mcp.ID) {
			mcps = append(mcps, mcp)
			allowedPaths[mcp.ID] = true
			allowedPaths[mcp.Subdir] = true
		}
	}
	if len(mcps) == 0 {
		return false
	}
	issues := make([]contracts.RepositoryScanIssue, 0, len(view.Checkout.Issues))
	for _, issue := range view.Checkout.Issues {
		for path := range allowedPaths {
			if issue.Subdir == path || (path != "" && strings.HasPrefix(issue.Subdir, path+"/")) {
				issues = append(issues, issue)
				break
			}
		}
	}
	view.Checkout.Mcps = mcps
	view.Checkout.Skills = nil
	view.Checkout.Issues = issues
	view.Spec.Username = ""
	view.Spec.SecretRef = ""
	view.Spec.MCPSelection = nil
	return true
}

// apiRepository answers GET, PUT and DELETE /api/repositories/:id.
func (api *API) apiRepository(w http.ResponseWriter, r *http.Request) {
	if api.apiGate(w, capabilityRepositories) {
		return
	}
	service := api.plane.Catalog()
	if service == nil {
		api.apiSubsystemUnavailable(w, "Repository catalog")
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	switch r.Method {
	case http.MethodGet:
		view, err := service.Get(ctx, id)
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if view == nil {
			apiError(w, http.StatusNotFound, "Unknown repository")
			return
		}
		if !api.scopeRepositoryView(r, view) {
			apiError(w, http.StatusNotFound, "Unknown repository")
			return
		}
		apiWriteJSON(w, http.StatusOK, apiRepositoryView{Spec: view.Spec, Checkout: view.Checkout})

	case http.MethodPut:
		body, ok := api.apiReadBodyOrFail(w, r)
		if !ok {
			return
		}
		var spec contracts.RepositorySpec
		if err := apiDecodeInto(body, &spec); err != nil {
			apiError(w, http.StatusBadRequest, "Invalid repository specification")
			return
		}
		// The path segment is authoritative, exactly like `{...body, id}`.
		spec.ID = id
		save := service.Put
		if r.Header.Get("If-None-Match") == "*" {
			save = service.Create
		}
		view, err := save(ctx, spec)
		if err != nil {
			if errors.Is(err, sourcecatalog.ErrRepositoryExists) {
				apiError(w, http.StatusPreconditionFailed, err.Error())
				return
			}
			if errors.Is(err, sourcecatalog.ErrDeclaredRepositories) {
				apiError(w, http.StatusConflict, err.Error())
				return
			}
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "repository.update", ServerID: id, Target: id})
		if err := api.apiPublish(ctx); err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		apiWriteJSON(w, http.StatusOK, apiRepositoryView{Spec: view.Spec, Checkout: view.Checkout})

	case http.MethodDelete:
		if err := service.Remove(ctx, id); err != nil {
			if errors.Is(err, sourcecatalog.ErrDeclaredRepositories) {
				apiError(w, http.StatusConflict, err.Error())
				return
			}
			var invalid *sourcecatalog.RepositorySpecError
			if errors.As(err, &invalid) {
				apiError(w, http.StatusBadRequest, err.Error())
				return
			}
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "repository.delete", ServerID: id, Target: id})
		if err := api.apiPublish(ctx); err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		apiWriteJSON(w, http.StatusOK, map[string]any{"ok": true})

	default:
		apiMethodNotAllowed(w, "GET, PUT, DELETE")
	}
}

// apiRepositorySync answers POST /api/repositories/:id/sync.
func (api *API) apiRepositorySync(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	if api.apiGate(w, capabilityRepositories) {
		return
	}
	service := api.plane.Catalog()
	if service == nil {
		api.apiSubsystemUnavailable(w, "Repository catalog")
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	if err := service.Sync(ctx, []string{id}); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "repository.sync", ServerID: id, Target: id})
	if err := api.apiRefreshDerivedState(ctx); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	view, err := service.Get(ctx, id)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if view == nil {
		apiError(w, http.StatusNotFound, "Unknown repository")
		return
	}
	apiWriteJSON(w, http.StatusOK, apiRepositoryView{Spec: view.Spec, Checkout: view.Checkout})
}

// apiRepositorySSHKeyView is the management view of a repository deploy key.
type apiRepositorySSHKeyView struct {
	RepoID    string `json:"repoId"`
	SecretRef string `json:"secretRef"`
	Managed   bool   `json:"managed"`
	PublicKey string `json:"publicKey"`
	Created   bool   `json:"created"`
}

// apiRepositorySSHKey answers GET and POST /api/repositories/:id/ssh-key.
// POST generates the key pair unless the body asks for a rotation.
func (api *API) apiRepositorySSHKey(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	if api.apiGate(w, capabilityRepositories) {
		return
	}
	ctx := r.Context()
	repoID := r.PathValue("id")
	if !sourcecatalog.RepositoryIDPattern.MatchString(repoID) {
		apiError(w, http.StatusBadRequest, "Invalid repository id")
		return
	}
	keys := api.plane.SSHKeys()
	if keys == nil {
		api.apiSubsystemUnavailable(w, "SSH key store")
		return
	}
	if r.Method == http.MethodGet {
		key, err := keys.RepositoryKey(ctx, repoID)
		if err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		if key == nil {
			apiError(w, http.StatusNotFound, "该仓库还没有专属 SSH 密钥")
			return
		}
		apiWriteJSON(w, http.StatusOK, apiRepositorySSHKeyView{
			RepoID: key.RepoID, SecretRef: key.PrivateKeyPath, Managed: true, PublicKey: key.PublicKey, Created: key.Created,
		})
		return
	}

	body, ok := api.apiReadBodyOrFail(w, r)
	if !ok {
		return
	}
	rotate := false
	if object := apiObjectBody(body); object != nil {
		if value, isBool := object["regenerate"].(bool); isBool {
			rotate = value
		}
	}
	var key *sshkeys.RepositorySSHKey
	var err error
	if rotate {
		key, err = keys.RegenerateRepositoryKey(ctx, repoID)
	} else {
		key, err = keys.EnsureRepositoryKey(ctx, repoID)
	}
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	action := "repository.sshKey.generate"
	if rotate {
		action = "repository.sshKey.rotate"
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{
		Action: action, Target: repoID + ":sha256:" + apiSSHKeyFingerprint(key.PublicKey),
	})
	apiWriteJSON(w, http.StatusOK, apiRepositorySSHKeyView{
		RepoID: key.RepoID, SecretRef: key.PrivateKeyPath, Managed: true, PublicKey: key.PublicKey, Created: key.Created,
	})
}
