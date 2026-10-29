package node

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/mcp-platform/gateway/internal/config"
)

func TestToolMetricsCollectWithoutPublicPrometheus(t *testing.T) {
	for _, tc := range []struct {
		name    string
		exposed bool
	}{{"private", false}, {"prometheus", true}} {
		t.Run(tc.name, func(t *testing.T) {
			n := newTestNode(t, func(c *config.Config) {
				c.ManagerToken = "control-secret"
				c.MetricsEnabled = tc.exposed
			})
			registerServer(t, n, "server", newFakeDownstream(t), true)
			call := doServe(t, n, http.MethodPost, "/mcp/server", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"secret":"must-not-retain"}}}`, nil)
			if call.Code != http.StatusOK || decodeJSON(t, call)["error"] != nil {
				t.Fatalf("call failed: %d %s", call.Code, call.Body.String())
			}
			result := doServe(t, n, http.MethodGet, "/internal/tool-metrics", "", http.Header{"Authorization": []string{"Bearer control-secret"}})
			var view struct {
				Enabled           bool `json:"enabled"`
				PrometheusEnabled bool `json:"prometheusEnabled"`
				Calls             []struct {
					Timestamp  int64   `json:"timestamp"`
					ServerID   string  `json:"serverId"`
					Tool       string  `json:"tool"`
					Status     string  `json:"status"`
					DurationMs float64 `json:"durationMs"`
				} `json:"calls"`
			}
			if err := json.Unmarshal(result.Body.Bytes(), &view); err != nil {
				t.Fatal(err)
			}
			if result.Code != http.StatusOK || !view.Enabled || view.PrometheusEnabled != tc.exposed || len(view.Calls) != 1 {
				t.Fatalf("internal metrics = %d %s", result.Code, result.Body.String())
			}
			observed := view.Calls[0]
			if observed.Timestamp <= 0 || observed.ServerID != "server" || observed.Tool != "echo" || observed.Status != "success" || observed.DurationMs < 0 {
				t.Fatalf("unexpected call: %+v", observed)
			}
			if strings.Contains(result.Body.String(), "must-not-retain") {
				t.Fatal("call arguments leaked into metrics")
			}
			want := http.StatusNotFound
			if tc.exposed {
				want = http.StatusOK
			}
			if public := doServe(t, n, http.MethodGet, "/metrics", "", nil); public.Code != want {
				t.Fatalf("public metrics status = %d, want %d", public.Code, want)
			}
		})
	}
}

func TestToolMetricsRequireControlCredential(t *testing.T) {
	for _, tc := range []struct {
		name, configured, presented string
		status                      int
	}{
		{"unconfigured", "", "", http.StatusServiceUnavailable},
		{"missing", "secret", "", http.StatusUnauthorized},
		{"incorrect", "secret", "Bearer incorrect", http.StatusUnauthorized},
		{"accepted", "secret", "Bearer secret", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := newTestNode(t, func(c *config.Config) { c.ManagerToken = tc.configured })
			result := doServe(t, n, http.MethodGet, "/internal/tool-metrics", "", http.Header{"Authorization": []string{tc.presented}})
			if result.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", result.Code, tc.status, result.Body.String())
			}
		})
	}
}
