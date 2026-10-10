package bootstrap

import (
	"os"
	"testing"
	"time"
)

func TestLoadNumericEnvironmentCompatibility(t *testing.T) {
	durationKeys := []string{
		"LOCAL_MCP_START_TIMEOUT_MS", "GATEWAY_POLL_INTERVAL_MS",
		"GATEWAY_APPLY_TIMEOUT_MS", "MCP_BUILD_TIMEOUT_MS",
		"MCP_POD_REFRESH_INTERVAL_MS", "LOCAL_MCP_WATCH_POLL_MS",
	}
	defaults := []time.Duration{120 * time.Second, 5 * time.Second, 15 * time.Second, 20 * time.Minute, 15 * time.Second, time.Second}
	cases := []struct {
		name, raw, integer string
		duration           time.Duration
		registry, builds   int
		useDefaults        bool
	}{
		{name: "empty retains defaults", useDefaults: true, registry: 5000, builds: 1},
		{name: "whitespace retains defaults", raw: " \t ", integer: " \t ", useDefaults: true, registry: 5000, builds: 1},
		{name: "invalid retains defaults", raw: "invalid", integer: "invalid", useDefaults: true, registry: 5000, builds: 1},
		{name: "numeric values are milliseconds", raw: "250", integer: "3", duration: 250 * time.Millisecond, registry: 3, builds: 3},
		{name: "surrounding whitespace is accepted", raw: " 250 ", integer: " 3 ", duration: 250 * time.Millisecond, registry: 3, builds: 3},
		{name: "duration syntax is accepted", raw: " 2s ", integer: "2", duration: 2 * time.Second, registry: 2, builds: 2},
		{name: "valid durations survive invalid integers", raw: "2s", integer: "invalid", duration: 2 * time.Second, registry: 5000, builds: 1},
		{name: "valid integers survive invalid durations", raw: "invalid", integer: "3", useDefaults: true, registry: 3, builds: 3},
		{name: "zero is retained except build concurrency", raw: "0", integer: "0", registry: 0, builds: 1},
		{name: "negative is retained except build concurrency", raw: "-1", integer: "-1", duration: -time.Millisecond, registry: -1, builds: 1},
		{name: "overflow retains defaults", raw: "999999999999999999999999", integer: "999999999999999999999999", useDefaults: true, registry: 5000, builds: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			originalArgs := os.Args
			os.Args = []string{"manager"}
			t.Cleanup(func() { os.Args = originalArgs })
			t.Setenv("PLATFORM_ROOT", t.TempDir())
			t.Setenv("GATEWAY_CONTROL_TOKEN", "test-control-token")
			t.Setenv("MANAGER_HOST", "127.0.0.1")
			t.Setenv("PORT", "8080")
			for _, key := range durationKeys {
				t.Setenv(key, tc.raw)
			}
			t.Setenv("REGISTRY_PORT", tc.integer)
			t.Setenv("MCP_BUILD_CONCURRENCY", tc.integer)
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			got := []time.Duration{cfg.LocalProcessStartTimeout, cfg.GatewayPollInterval, cfg.GatewayApplyTimeout, cfg.BuildTimeout, cfg.PodRefreshInterval, cfg.LocalWatchPollInterval}
			for i, key := range durationKeys {
				want := tc.duration
				if tc.useDefaults {
					want = defaults[i]
				}
				if got[i] != want {
					t.Errorf("%s = %v, want %v", key, got[i], want)
				}
			}
			if cfg.RegistryPort != tc.registry || cfg.BuildConcurrency != tc.builds {
				t.Errorf("registry/builds = %d/%d, want %d/%d", cfg.RegistryPort, cfg.BuildConcurrency, tc.registry, tc.builds)
			}
		})
	}
}
