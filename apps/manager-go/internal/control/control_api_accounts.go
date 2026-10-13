package control

import (
	"errors"
	"net/http"

	"github.com/mcp-platform/manager/internal/accounts"
)

type createAccountInput struct {
	Username    string        `json:"username"`
	DisplayName string        `json:"displayName"`
	Password    string        `json:"password"`
	Role        accounts.Role `json:"role"`
	Enabled     *bool         `json:"enabled"`
	MCPIDs      []string      `json:"mcpIds"`
}
type updateAccountInput struct {
	Username    *string        `json:"username"`
	DisplayName *string        `json:"displayName"`
	Password    *string        `json:"password"`
	Role        *accounts.Role `json:"role"`
	Enabled     *bool          `json:"enabled"`
	MCPIDs      *[]string      `json:"mcpIds"`
}

func (api *ControlAPI) apiAccounts(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet, http.MethodPost) || !api.requireAdmin(w, r) {
		return
	}
	if r.Method == http.MethodGet {
		items, err := api.accounts.List(r.Context())
		if err != nil {
			api.logger.Error("list management accounts", "error", err)
			apiError(w, http.StatusInternalServerError, "Account service is unavailable")
			return
		}
		apiWriteJSON(w, 200, items)
		return
	}
	var in createAccountInput
	if !api.decodeAccountBody(w, r, &in) {
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	a, err := api.accounts.Create(r.Context(), accounts.CreateInput{Username: in.Username, DisplayName: in.DisplayName, Password: in.Password, Role: in.Role, Enabled: enabled, MCPIDs: in.MCPIDs})
	if err != nil {
		accountError(w, err)
		return
	}
	apiWriteJSON(w, 201, a)
}
func (api *ControlAPI) apiAccount(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPut, http.MethodDelete) || !api.requireAdmin(w, r) {
		return
	}
	id := r.PathValue("id")
	if r.Method == http.MethodDelete {
		if err := api.accounts.Delete(r.Context(), id); err != nil {
			accountError(w, err)
			return
		}
		apiWriteJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	var in updateAccountInput
	if !api.decodeAccountBody(w, r, &in) {
		return
	}
	a, err := api.accounts.Update(r.Context(), id, accounts.UpdateInput{Username: in.Username, DisplayName: in.DisplayName, Password: in.Password, Role: in.Role, Enabled: in.Enabled, MCPIDs: in.MCPIDs})
	if err != nil {
		accountError(w, err)
		return
	}
	apiWriteJSON(w, 200, a)
}

func accountError(w http.ResponseWriter, err error) {
	status := 400
	switch {
	case errors.Is(err, accounts.ErrCredentials):
		status = 401
	case errors.Is(err, accounts.ErrNotFound):
		status = 404
	case errors.Is(err, accounts.ErrInitialized), errors.Is(err, accounts.ErrUsernameExists), errors.Is(err, accounts.ErrLastAdmin):
		status = 409
	}
	apiError(w, status, err.Error())
}
