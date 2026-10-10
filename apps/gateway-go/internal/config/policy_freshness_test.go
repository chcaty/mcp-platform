package config

import (
	"testing"
	"time"
)

func TestAuthorizationStalenessOptInConfiguration(t *testing.T) {
	clearConfigEnv(t)
	c, err := load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.AuthorizationMaxStale != 0 {
		t.Fatal("default LKG serving changed")
	}
	t.Setenv("GATEWAY_AUTHORIZATION_MAX_STALE_MS", "60000")
	c, err = load(nil)
	if err != nil || c.AuthorizationMaxStale != time.Minute {
		t.Fatalf("bound=%v err=%v", c, err)
	}
	for _, invalid := range []string{"-1", "invalid", "288230376151711744", "9223372036854775807"} {
		t.Setenv("GATEWAY_AUTHORIZATION_MAX_STALE_MS", invalid)
		if _, err := load(nil); err == nil {
			t.Fatalf("invalid security bound %q silently disabled", invalid)
		}
	}
}
