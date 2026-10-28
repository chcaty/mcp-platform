package adminapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	gatewaynodes "github.com/mcp-platform/manager/internal/gateway/nodes"
)

func TestFetchGatewayToolMetrics(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/tool-metrics" || r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("unexpected request: %s %s", r.URL.Path, r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"enabled":true,"series":[{"serverId":"s","tool":"t","success":1,"error":0,"durationSum":0.2,"count":1}],"recent":[{"minuteStart":1800000000000,"serverId":"s","tool":"t","success":1,"error":0,"durationSum":0.2,"count":1}]}`))
	}))
	defer server.Close()
	result := fetchGatewayToolMetrics(context.Background(), gatewaynodes.Input{ID: "node", URL: server.URL}, "secret")
	if result.Status != "ok" || !result.Enabled || len(result.Series) != 1 || len(result.Recent) != 1 || result.Recent[0].MinuteStart != 1_800_000_000_000 || result.Recent[0].Count != 1 {
		t.Fatalf("Gateway metrics decode failed: %+v", result)
	}
}
