package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/mcp-platform/manager/internal/catalog"
	"github.com/mcp-platform/manager/internal/gatewaynodes"
	"github.com/mcp-platform/manager/internal/platform"
	"github.com/mcp-platform/manager/internal/registryprobe"
	"github.com/mcp-platform/manager/internal/sshkeys"
)

// --- Session, settings and inventory -------------------------------------

// apiMe answers GET /api/me with the current management account. It does not
// expose an MCP UserContext; the Playground resolves that independently via
// platform_get_current_user.
func (api *ControlAPI) apiMe(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
		return // wrong method: the 405 and its Allow header are written
	}
	view := apiManagementIdentityView{
		ID:        apiConsoleSubject,
		Username:  apiConsoleUsername,
		Role:      "admin",
		MCPIDs:    []string{},
		CanManage: true,
	}
	if account := api.currentAccount(r); account != nil {
		view.ID = account.ID
		view.Username = account.Username
		view.DisplayName = account.DisplayName
		view.Role = string(account.Role)
		// make+copy, not append([]string(nil), ...): appending zero elements onto a
		// nil slice returns nil, which encodes as null. The Console dereferences
		// mcpIds directly (`account.mcpIds.join(", ")`), so it must stay an array.
		view.MCPIDs = make([]string, len(account.MCPIDs))
		copy(view.MCPIDs, account.MCPIDs)
		view.CanManage = account.IsAdmin()
	}
	apiWriteJSON(w, http.StatusOK, view)
}

// apiModeView is the /api/settings/mode body: the resolved hosting mode plus
// the Gateway addresses the Console shows.
type apiModeView struct {
	platform.HostingModeInfo
	GatewayPublicBaseURL string `json:"gatewayPublicBaseUrl,omitempty"`
	GatewayClusterURL    string `json:"gatewayClusterUrl,omitempty"`
	RepositoriesManaged  bool   `json:"repositoriesManaged"`
}

// apiSettingsMode answers GET /api/settings/mode.
func (api *ControlAPI) apiSettingsMode(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
		return // wrong method: the 405 and its Allow header are written
	}
	managed := api.plane != nil && api.plane.Catalog() != nil && api.plane.Catalog().Declared()
	apiWriteJSON(w, http.StatusOK, apiModeView{
		HostingModeInfo:      api.apiHostingInfo(),
		GatewayPublicBaseURL: apiGatewayPublicBaseURL(),
		GatewayClusterURL:    apiConfiguredBaseURL(apiGatewayClusterURL()),
		RepositoriesManaged:  managed,
	})
}

// apiInfraStatusView is the /api/settings/infra-status body.
type apiInfraStatusView struct {
	Gateway  apiInfraGatewayView  `json:"gateway"`
	Buildkit any                  `json:"buildkit"`
	Registry registryprobe.Status `json:"registry"`
}

// apiInfraGatewayView nests the probed Gateway nodes.
type apiInfraGatewayView struct {
	Nodes []gatewaynodes.GatewayNodeStatus `json:"nodes"`
}

// apiSettingsInfraStatus answers GET /api/settings/infra-status.
func (api *ControlAPI) apiSettingsInfraStatus(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
		return // wrong method: the 405 and its Allow header are written
	}
	if api.apiGate(w, capabilityRuntimeInfrastructure) {
		return
	}
	builds := api.plane.Builds()
	if builds == nil {
		api.apiSubsystemUnavailable(w, "Build manager")
		return
	}
	ctx := r.Context()
	// The registry probe runs beside the Gateway and BuildKit checks: a registry
	// on the far side of a VPN must not delay the two local indicators.
	registryDone := make(chan registryprobe.Status, 1)
	go func() { registryDone <- api.apiImageRegistryStatus(ctx) }()
	nodes := gatewaynodes.ProbeGatewayNodes(ctx, apiGatewayProbeInputs(ctx), 0)
	status, err := builds.Status(ctx)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	apiWriteJSON(w, http.StatusOK, apiInfraStatusView{
		Gateway:  apiInfraGatewayView{Nodes: nodes},
		Buildkit: status,
		Registry: <-registryDone,
	})
}

// apiImageRegistryStatus probes the registry built images are pushed to. The
// address comes from the image namespace the build path already uses, so the
// indicator cannot report a registry nothing publishes to.
func (api *ControlAPI) apiImageRegistryStatus(ctx context.Context) registryprobe.Status {
	namespace := ""
	if api.plane != nil {
		if catalogService := api.plane.Catalog(); catalogService != nil {
			namespace = catalogService.ImageNamespace()
		}
	}
	return registryprobe.Probe(ctx, namespace, 0)
}

// apiSettingsSSHPublicKey answers GET and POST /api/settings/ssh-public-key.
//
// The explicit `secretRef` lookup wins; then MCP_GIT_SSH_SECRET when the
// operator supplied one; then the platform-managed auto-generated key.
func (api *ControlAPI) apiSettingsSSHPublicKey(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	if api.apiGate(w, capabilityRuntimeInfrastructure) {
		return
	}
	ctx := r.Context()
	var body any
	if r.Method == http.MethodPost {
		decoded, ok := api.apiReadBodyOrFail(w, r)
		if !ok {
			return
		}
		body = decoded
	}
	requested := ""
	if object := apiObjectBody(body); object != nil {
		if value, ok := apiStringField(object, "secretRef"); ok {
			requested = value
		}
	} else {
		requested = r.URL.Query().Get("secretRef")
	}

	if strings.TrimSpace(requested) != "" {
		reference := strings.TrimSpace(requested)
		privateKey, err := platform.ReadSecret(reference)
		if err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		publicKey, err := sshkeys.SSHPublicKeyLine(privateKey)
		if err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "settings.sshPublicKey.view", Target: reference})
		apiWriteJSON(w, http.StatusOK, map[string]any{"secretRef": reference, "managed": false, "publicKey": publicKey})
		return
	}

	if reference := catalog.PlatformSecretRef(); reference != "" {
		privateKey, err := platform.ReadSecret(reference)
		if err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		publicKey, err := sshkeys.SSHPublicKeyLine(privateKey)
		if err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "settings.sshPublicKey.view", Target: reference})
		apiWriteJSON(w, http.StatusOK, map[string]any{"secretRef": reference, "managed": false, "publicKey": publicKey})
		return
	}

	keys := api.plane.SSHKeys()
	if keys == nil {
		api.apiSubsystemUnavailable(w, "SSH key store")
		return
	}
	publicKey, err := keys.PublicKey(ctx)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	secretRef, err := keys.EnsurePrivateKeyPath(ctx)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "settings.sshPublicKey.view", Target: secretRef})
	apiWriteJSON(w, http.StatusOK, map[string]any{"secretRef": secretRef, "managed": true, "publicKey": publicKey})
}

// apiSSHKeyFingerprint is the short, non-secret identifier used in audit rows.
func apiSSHKeyFingerprint(publicKey string) string {
	sum := sha256.Sum256([]byte(publicKey))
	return hex.EncodeToString(sum[:])[:16]
}
