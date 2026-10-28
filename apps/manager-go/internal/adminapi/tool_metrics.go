package adminapi

import (
	"net/http"
	"os"
	"strings"

	gatewaynodes "github.com/mcp-platform/manager/internal/gateway/nodes"
)

type apiToolMetricsView struct {
	Nodes []gatewaynodes.ToolMetrics `json:"nodes"`
}

func apiToolMetricsToken() string {
	for _, name := range []string{"GATEWAY_CONTROL_TOKEN", "CONTROL_PLANE_TOKEN", "INTERNAL_SERVICE_TOKEN"} {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}
	// bootstrap.resolveControlToken uses the same development-only fallback.
	return "dev-control-token"
}

func (api *API) apiSettingsToolMetrics(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
		return
	}
	inputs := apiGatewayProbeInputs(r.Context())
	results := gatewaynodes.ReadToolMetrics(r.Context(), inputs, apiToolMetricsToken())
	apiWriteJSON(w, http.StatusOK, apiToolMetricsView{Nodes: results})
}
