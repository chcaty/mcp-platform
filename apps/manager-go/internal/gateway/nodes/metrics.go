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

// ToolCall is a bounded, completed call sample. It never contains arguments,
// results, credentials or user identifiers.
type ToolCall struct {
	Timestamp  int64   `json:"timestamp"`
	ServerID   string  `json:"serverId"`
	Tool       string  `json:"tool"`
	Status     string  `json:"status"`
	DurationMs float64 `json:"durationMs"`
}

// ToolMetrics is a node's metrics response or its individual read failure.
type ToolMetrics struct {
	ID                string             `json:"id"`
	Status            string             `json:"status"`
	Enabled           bool               `json:"enabled,omitempty"`
	PrometheusEnabled *bool              `json:"prometheusEnabled,omitempty"`
	Series            []ToolMetricSeries `json:"series"`
	Recent            []ToolMetricMinute `json:"recent"`
	Calls             []ToolCall         `json:"calls"`
	Error             string             `json:"error,omitempty"`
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
	const maxResponseBytes = 16 << 20
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return fail(err)
	}
	if len(data) > maxResponseBytes {
		return fail(fmt.Errorf("Gateway metrics response exceeds 16 MiB"))
	}
	var payload struct {
		Enabled           *bool              `json:"enabled"`
		PrometheusEnabled *bool              `json:"prometheusEnabled"`
		Series            []ToolMetricSeries `json:"series"`
		Recent            []ToolMetricMinute `json:"recent"`
		Calls             []ToolCall         `json:"calls"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return fail(err)
	}
	if payload.Enabled == nil || payload.Series == nil {
		return fail(fmt.Errorf("invalid Gateway metrics response"))
	}
	result.Status = "ok"
	result.Enabled = *payload.Enabled
	result.PrometheusEnabled = payload.PrometheusEnabled
	result.Series = payload.Series
	result.Recent = payload.Recent
	result.Calls = payload.Calls
	return result
}
