package adminapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gatewaynodes "github.com/mcp-platform/manager/internal/gateway/nodes"
)

func TestToolMetricsQueryValidationPrecedesGatewayRequests(t *testing.T) {
	var requests atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"enabled":true,"series":[],"recent":[],"calls":[]}`))
	}))
	t.Cleanup(gateway.Close)
	t.Setenv("GATEWAY_NODES", "test="+gateway.URL)
	t.Setenv("RUNTIME_PROVIDER", "")
	api := &API{}
	for _, query := range []string{"windowMinutes=10", "windowMinutes=", "windowMinutes=15&windowMinutes=60", "status=unknown", "minDurationMs=NaN", "minDurationMs=Inf", "minDurationMs=-1", "minDurationMs=3600001", "tool=" + strings.Repeat("t", 513)} {
		t.Run(query[:min(len(query), 60)], func(t *testing.T) {
			response := httptest.NewRecorder()
			api.apiSettingsToolMetrics(response, httptest.NewRequest(http.MethodGet, "/api/settings/tool-metrics?"+query, nil))
			if response.Code != http.StatusBadRequest {
				t.Fatalf("response = %d %s", response.Code, response.Body.String())
			}
		})
	}
	if requests.Load() != 0 {
		t.Fatalf("invalid filters triggered %d Gateway requests", requests.Load())
	}
}

func TestToolMetricsReadModelKeepsRawNodesAndSeparatesCallFilters(t *testing.T) {
	now := time.Now()
	minute := now.Truncate(time.Minute).UnixMilli()
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer metrics-control" {
			t.Error("Gateway request lost its internal control credential")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"enabled": true, "prometheusEnabled": false,
			"series": []map[string]any{{"serverId": "s", "tool": "t", "success": 4, "error": 1, "count": 5, "durationSum": 2.0}},
			"recent": []map[string]any{{"minuteStart": minute, "serverId": "s", "tool": "t", "success": 1, "error": 1, "count": 2, "durationSum": 1.0}},
			"calls": []map[string]any{
				{"timestamp": now.UnixMilli(), "serverId": "s", "tool": "t", "status": "error", "durationMs": 900.0},
				{"timestamp": now.UnixMilli() - 1, "serverId": "s", "tool": "t", "status": "success", "durationMs": 100.0},
			},
		})
	}))
	t.Cleanup(gateway.Close)
	t.Setenv("GATEWAY_NODES", "test="+gateway.URL)
	t.Setenv("GATEWAY_CONTROL_TOKEN", "metrics-control")
	t.Setenv("RUNTIME_PROVIDER", "")
	response := httptest.NewRecorder()
	(&API{}).apiSettingsToolMetrics(response, httptest.NewRequest(http.MethodGet, "/api/settings/tool-metrics?windowMinutes=15&serverId=s&tool=t&nodeId=test&status=error&minDurationMs=500", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("response = %d %s", response.Code, response.Body.String())
	}
	var view gatewaynodes.ToolMetricsView
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Nodes) != 1 || len(view.Nodes[0].Calls) != 2 || view.Nodes[0].PrometheusEnabled == nil || *view.Nodes[0].PrometheusEnabled {
		t.Fatalf("raw node view or Prometheus setting was lost: %+v", view.Nodes)
	}
	if view.Summary.Count != 2 || view.Cumulative.Count != 5 || len(view.Calls) != 1 || view.Calls[0].NodeID != "test" || view.Calls[0].Status != "error" || !view.Coverage.CallsAvailable {
		t.Fatalf("unexpected read model: %+v", view)
	}
}

func TestParseToolMetricsQueryDefaultsAndFractionalDuration(t *testing.T) {
	query, err := parseToolMetricsQuery(url.Values{})
	if err != nil || query.WindowMinutes != 60 || query.Status != "all" {
		t.Fatalf("defaults = %+v, %v", query, err)
	}
	query, err = parseToolMetricsQuery(url.Values{"windowMinutes": {"30"}, "minDurationMs": {"0.5"}, "status": {"success"}})
	if err != nil || query.WindowMinutes != 30 || query.MinDurationMs != .5 || query.Status != "success" {
		t.Fatalf("fractional threshold = %+v, %v", query, err)
	}
}
