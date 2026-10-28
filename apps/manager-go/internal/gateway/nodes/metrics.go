// Package nodes discovers and observes Gateway replicas.
package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/mcp-platform/manager/internal/foundation/httpx"
	"golang.org/x/sync/errgroup"
)

// ToolMetricSeries contains one tool's cumulative Gateway counters.
type ToolMetricSeries struct {
	ServerID    string  `json:"serverId"`
	Tool        string  `json:"tool"`
	Success     uint64  `json:"success"`
	Error       uint64  `json:"error"`
	DurationSum float64 `json:"durationSum"`
	Count       uint64  `json:"count"`
}

// ToolMetricMinute adds the time bucket for recent activity.
type ToolMetricMinute struct {
	ToolMetricSeries
	MinuteStart int64 `json:"minuteStart"`
}

// ToolMetrics is a node's metrics response or its individual read failure.
type ToolMetrics struct {
	ID      string             `json:"id"`
	Status  string             `json:"status"`
	Enabled bool               `json:"enabled,omitempty"`
	Series  []ToolMetricSeries `json:"series"`
	Recent  []ToolMetricMinute `json:"recent,omitempty"`
	Error   string             `json:"error,omitempty"`
}

// ReadToolMetrics reads bounded per-node metrics in input order. A failed node
// does not cancel healthy siblings; its error is retained in its own result.
func ReadToolMetrics(ctx context.Context, nodes []Input, token string) []ToolMetrics {
	results := make([]ToolMetrics, len(nodes))
	var workers errgroup.Group
	workers.SetLimit(maxConcurrentProbes)
	for index, input := range nodes {
		workers.Go(func() error {
			results[index] = fetchGatewayToolMetrics(ctx, input, token)
			return nil
		})
	}
	_ = workers.Wait() // Individual errors are represented in results.
	return results
}

func fetchGatewayToolMetrics(ctx context.Context, input Input, token string) ToolMetrics {
	id := input.ID
	if id == "" {
		id = input.URL
	}
	result := ToolMetrics{ID: id, Status: "error", Series: []ToolMetricSeries{}}
	fail := func(err error) ToolMetrics { result.Error = err.Error(); return result }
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
	response, err := httpx.WithoutRedirects(nil).Do(request)
	if err != nil {
		return fail(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fail(fmt.Errorf("Gateway returned HTTP %d", response.StatusCode))
	}
	var payload struct {
		Enabled *bool              `json:"enabled"`
		Series  []ToolMetricSeries `json:"series"`
		Recent  []ToolMetricMinute `json:"recent"`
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
