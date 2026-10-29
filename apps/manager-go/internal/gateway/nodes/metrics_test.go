package nodes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestToolMetricsPreservesEmptyRecentWindow(t *testing.T) {
	for _, tc := range []struct {
		name   string
		recent []ToolMetricMinute
		want   string
	}{
		{name: "empty supported window", recent: []ToolMetricMinute{}, want: "[]"},
		{name: "legacy node without minute data", recent: nil, want: "null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(ToolMetrics{ID: "gateway", Status: "ok", Enabled: true, Series: []ToolMetricSeries{}, Recent: tc.recent})
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(data, &fields); err != nil {
				t.Fatal(err)
			}
			if got := string(fields["recent"]); got != tc.want {
				t.Fatalf("recent = %q, want %s so callers can distinguish no activity from unavailable data", got, tc.want)
			}
		})
	}
}

func TestGatewayToolMetricsDoesNotForwardCredentialsOnRedirect(t *testing.T) {
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
		_, _ = w.Write([]byte(`{"enabled":true,"series":[]}`))
	}))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer origin.Close()
	result := fetchGatewayToolMetrics(t.Context(), Input{URL: origin.URL}, "secret")
	if redirected.Load() != 0 || result.Status != "error" {
		t.Fatalf("redirect target requests = %d, status = %s", redirected.Load(), result.Status)
	}
}

func TestFetchGatewayToolMetrics(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/tool-metrics" || r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("unexpected request: %s %s", r.URL.Path, r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"enabled":true,"series":[{"serverId":"s","tool":"t","success":1,"error":0,"durationSum":0.2,"count":1}],"recent":[{"minuteStart":1800000000000,"serverId":"s","tool":"t","success":1,"error":0,"durationSum":0.2,"count":1}]}`))
	}))
	defer server.Close()
	result := fetchGatewayToolMetrics(context.Background(), Input{ID: "node", URL: server.URL}, "secret")
	if result.Status != "ok" || !result.Enabled || len(result.Series) != 1 || len(result.Recent) != 1 || result.Recent[0].MinuteStart != 1_800_000_000_000 || result.Recent[0].Count != 1 {
		t.Fatalf("Gateway metrics decode failed: %+v", result)
	}
}

func TestFetchGatewayToolMetricsBoundsResponse(t *testing.T) {
	for _, tc := range []struct {
		name      string
		padding   int
		wantError bool
	}{
		{name: "accepts bounded payload above the old limit", padding: 2 << 20},
		{name: "rejects response larger than sixteen MiB", padding: 16 << 20, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"enabled":true,"series":[],"recent":[],"calls":[],"prometheusEnabled":false,"padding":"` + strings.Repeat("x", tc.padding) + `"}`
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			t.Cleanup(server.Close)
			result := fetchGatewayToolMetrics(t.Context(), Input{ID: "node", URL: server.URL}, "token")
			if tc.wantError {
				if result.Status != "error" || !strings.Contains(result.Error, "exceeds 16 MiB") {
					t.Fatalf("oversized response was not bounded: %+v", result)
				}
				return
			}
			if result.Status != "ok" || result.Calls == nil || result.Recent == nil || result.PrometheusEnabled == nil || *result.PrometheusEnabled {
				t.Fatalf("supported empty data or independent export setting was lost: %+v", result)
			}
		})
	}
}
