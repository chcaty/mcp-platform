package adminapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/mcp-platform/manager/internal/gatewaynodes"
)

type apiToolMetricSeries struct {
	ServerID    string  `json:"serverId"`
	Tool        string  `json:"tool"`
	Success     uint64  `json:"success"`
	Error       uint64  `json:"error"`
	DurationSum float64 `json:"durationSum"`
	Count       uint64  `json:"count"`
}

type apiToolMetricMinute struct {
	apiToolMetricSeries
	MinuteStart int64 `json:"minuteStart"`
}

type apiGatewayToolMetrics struct {
	ID      string                `json:"id"`
	Status  string                `json:"status"`
	Enabled bool                  `json:"enabled,omitempty"`
	Series  []apiToolMetricSeries `json:"series"`
	Recent  []apiToolMetricMinute `json:"recent,omitempty"`
	Error   string                `json:"error,omitempty"`
}

type apiToolMetricsView struct {
	Nodes []apiGatewayToolMetrics `json:"nodes"`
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
	results := make([]apiGatewayToolMetrics, len(inputs))
	var workers sync.WaitGroup
	for index, input := range inputs {
		workers.Add(1)
		go func(index int, input gatewaynodes.GatewayNodeInput) {
			defer workers.Done()
			results[index] = fetchGatewayToolMetrics(r.Context(), input, apiToolMetricsToken())
		}(index, input)
	}
	workers.Wait()
	apiWriteJSON(w, http.StatusOK, apiToolMetricsView{Nodes: results})
}

func fetchGatewayToolMetrics(ctx context.Context, input gatewaynodes.GatewayNodeInput, token string) apiGatewayToolMetrics {
	id := input.ID
	if id == "" {
		id = input.URL
	}
	result := apiGatewayToolMetrics{ID: id, Status: "error", Series: []apiToolMetricSeries{}}
	fail := func(err error) apiGatewayToolMetrics { result.Error = err.Error(); return result }
	base, err := url.Parse(input.URL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return fail(fmt.Errorf("invalid Gateway URL"))
	}
	endpoint := base.ResolveReference(&url.URL{Path: "/internal/tool-metrics"})
	requestCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return fail(err)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fail(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fail(fmt.Errorf("Gateway returned HTTP %d", response.StatusCode))
	}
	var payload struct {
		Enabled *bool                 `json:"enabled"`
		Series  []apiToolMetricSeries `json:"series"`
		Recent  []apiToolMetricMinute `json:"recent"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&payload); err != nil {
		return fail(err)
	}
	if payload.Enabled == nil || payload.Series == nil {
		return fail(fmt.Errorf("invalid Gateway metrics response"))
	}
	result.Status = "ok"
	result.Enabled = *payload.Enabled
	result.Series = payload.Series
	result.Recent = payload.Recent
	return result
}
