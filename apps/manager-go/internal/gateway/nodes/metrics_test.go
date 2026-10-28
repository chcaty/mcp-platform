package nodes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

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
