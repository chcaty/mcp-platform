package adminapi

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	gatewaynodes "github.com/mcp-platform/manager/internal/gateway/nodes"
)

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
	query, err := parseToolMetricsQuery(r.URL.Query())
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	inputs := apiGatewayProbeInputs(r.Context())
	results := gatewaynodes.ReadToolMetrics(r.Context(), inputs, apiToolMetricsToken())
	apiWriteJSON(w, http.StatusOK, gatewaynodes.SummarizeToolMetrics(results, query, time.Now()))
}

func parseToolMetricsQuery(values url.Values) (gatewaynodes.ToolMetricsQuery, error) {
	query := gatewaynodes.ToolMetricsQuery{WindowMinutes: 60, Status: "all"}
	for _, field := range []string{"windowMinutes", "serverId", "tool", "nodeId", "status", "minDurationMs"} {
		if len(values[field]) > 1 {
			return query, fmt.Errorf("%s must be provided only once", field)
		}
	}
	if values.Has("windowMinutes") {
		minutes, err := strconv.Atoi(values.Get("windowMinutes"))
		if err != nil || (minutes != 15 && minutes != 30 && minutes != 60) {
			return query, fmt.Errorf("windowMinutes must be 15, 30 or 60")
		}
		query.WindowMinutes = minutes
	}
	for _, field := range []struct {
		name   string
		target *string
		max    int
	}{{"serverId", &query.ServerID, 256}, {"tool", &query.Tool, 512}, {"nodeId", &query.NodeID, 2048}} {
		*field.target = strings.TrimSpace(values.Get(field.name))
		if len(*field.target) > field.max {
			return query, fmt.Errorf("%s is too long", field.name)
		}
	}
	if value := values.Get("status"); value != "" {
		if value != "all" && value != "success" && value != "error" {
			return query, fmt.Errorf("status must be all, success or error")
		}
		query.Status = value
	}
	if values.Has("minDurationMs") {
		duration, err := strconv.ParseFloat(values.Get("minDurationMs"), 64)
		if err != nil || math.IsNaN(duration) || math.IsInf(duration, 0) || duration < 0 || duration > 3_600_000 {
			return query, fmt.Errorf("minDurationMs must be between 0 and 3600000")
		}
		query.MinDurationMs = duration
	}
	return query, nil
}
