package config

import (
	"testing"
	"time"
)

func TestLoadEnvironmentCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name                                string
		port, duration, multiplier, address string
		wantPort                            int
		wantDuration                        time.Duration
		wantMultiplier                      float64
		wantAddress                         string
	}{
		{name: "empty defaults", wantPort: 8090, wantDuration: 5 * time.Second, wantMultiplier: 2, wantAddress: "http://127.0.0.1:8080"},
		{name: "valid values", port: "8091", duration: "1500", multiplier: "2.5", address: "http://manager:8080", wantPort: 8091, wantDuration: 1500 * time.Millisecond, wantMultiplier: 2.5, wantAddress: "http://manager:8080"},
		{name: "invalid values retain defaults", port: "junk", duration: "junk", multiplier: "junk", wantPort: 8090, wantDuration: 5 * time.Second, wantMultiplier: 2, wantAddress: "http://127.0.0.1:8080"},
		{name: "duration syntax", duration: "2m", wantPort: 8090, wantDuration: 2 * time.Minute, wantMultiplier: 2, wantAddress: "http://127.0.0.1:8080"},
		{name: "numeric whitespace retains defaults", port: " 8091 ", duration: " 1500 ", multiplier: " 2.5 ", wantPort: 8090, wantDuration: 5 * time.Second, wantMultiplier: 2, wantAddress: "http://127.0.0.1:8080"},
		{name: "zero duration is preserved", duration: "0", wantPort: 8090, wantDuration: 0, wantMultiplier: 2, wantAddress: "http://127.0.0.1:8080"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearConfigEnv(t)
			t.Setenv("PLATFORM_ROOT", t.TempDir())
			t.Setenv("GATEWAY_PORT", tc.port)
			t.Setenv("GATEWAY_POLL_INTERVAL_MS", tc.duration)
			t.Setenv("GATEWAY_ADMISSION_CEILING_MULTIPLIER", tc.multiplier)
			t.Setenv("GATEWAY_CONTROL_ADDRESS", tc.address)
			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Port != tc.wantPort {
				t.Errorf("port = %d, want %d", cfg.Port, tc.wantPort)
			}
			if cfg.PollInterval != tc.wantDuration {
				t.Errorf("duration = %v, want %v", cfg.PollInterval, tc.wantDuration)
			}
			if cfg.AdmissionCeilingMultiplier != tc.wantMultiplier {
				t.Errorf("multiplier = %v, want %v", cfg.AdmissionCeilingMultiplier, tc.wantMultiplier)
			}
			if cfg.ControlAddress != tc.wantAddress {
				t.Errorf("address = %q, want %q", cfg.ControlAddress, tc.wantAddress)
			}
		})
	}
}
