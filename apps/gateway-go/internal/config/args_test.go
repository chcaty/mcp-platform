package config

import "testing"

func TestFlagValueForms(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		args  []string
		want  string
		found bool
	}{
		{"inline", []string{"--port=9000"}, "9000", true},
		{"separated", []string{"--port", "9000"}, "9000", true},
		{"inline wins over separated", []string{"--port", "1111", "--port=2222"}, "2222", true},
		{"inline wins regardless of order", []string{"--port=2222", "--port", "1111"}, "2222", true},
		{"unrelated args are ignored", []string{"--verbose", "--metrics", "--port=9000"}, "9000", true},
		{"absent", []string{"--other=1"}, "", false},
		// Node's `process.argv[index + 1]` is undefined for a trailing flag, so its
		// `?? env` falls through: the flag counts as absent, not as an empty value.
		{"trailing separated flag is absent", []string{"--port"}, "", false},
		{"empty inline value is present", []string{"--port="}, "", true},
		// A different flag must not satisfy the lookup by prefix.
		{"no prefix confusion", []string{"--portable=1"}, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, found := flagValue(tc.args, "port")
			if got != tc.want || found != tc.found {
				t.Fatalf("flagValue(%v) = (%q, %v), want (%q, %v)", tc.args, got, found, tc.want, tc.found)
			}
		})
	}
}

// TestApplyArgsOverridesEveryFlag covers all four arguments the Node Gateway
// accepts. Covering only --port would leave the other three silently ignored,
// which is the bug this whole file exists to fix.
func TestApplyArgsOverridesEveryFlag(t *testing.T) {
	t.Parallel()
	c := &Config{
		Port:           8090,
		ControlAddress: "http://env:8080",
		LKGPath:        "env-lkg.json",
		AuditPath:      "env-audit.jsonl",
	}
	err := applyArgs(c, []string{
		"--port", "9001",
		"--control=http://flag:9999",
		"--lkg", "/tmp/flag-lkg.json",
		"--audit=/tmp/flag-audit.jsonl",
	})
	if err != nil {
		t.Fatalf("applyArgs: %v", err)
	}
	if c.Port != 9001 {
		t.Errorf("Port = %d, want 9001", c.Port)
	}
	if c.ControlAddress != "http://flag:9999" {
		t.Errorf("ControlAddress = %q, want http://flag:9999", c.ControlAddress)
	}
	if c.LKGPath != "/tmp/flag-lkg.json" {
		t.Errorf("LKGPath = %q", c.LKGPath)
	}
	if c.AuditPath != "/tmp/flag-audit.jsonl" {
		t.Errorf("AuditPath = %q", c.AuditPath)
	}
}

// TestApplyArgsLeavesConfigAloneWithoutFlags pins that an argv the Gateway does
// not own (a test binary's, a supervisor's) cannot change anything.
func TestApplyArgsLeavesConfigAloneWithoutFlags(t *testing.T) {
	t.Parallel()
	c := &Config{
		Port:           8090,
		ControlAddress: "http://env:8080",
		LKGPath:        "env-lkg.json",
		AuditPath:      "env-audit.jsonl",
	}
	err := applyArgs(c, []string{
		"-test.v", "-test.run=TestX", "--test.timeout=10m", "--portable=1", "positional",
	})
	if err != nil {
		t.Fatalf("applyArgs: %v", err)
	}
	if c.Port != 8090 || c.ControlAddress != "http://env:8080" || c.LKGPath != "env-lkg.json" || c.AuditPath != "env-audit.jsonl" {
		t.Fatalf("unrelated arguments changed the configuration: %+v", c)
	}
}

// TestApplyArgsIgnoresBlankStrings: a blank value is never what the caller meant
// for an address or a path, and Node's `??` would accept "" happily.
func TestApplyArgsIgnoresBlankStrings(t *testing.T) {
	t.Parallel()
	c := &Config{ControlAddress: "http://env:8080", LKGPath: "env-lkg.json", AuditPath: "env-audit.jsonl"}
	if err := applyArgs(c, []string{"--control=", "--lkg=   ", "--audit", ""}); err != nil {
		t.Fatalf("applyArgs: %v", err)
	}
	if c.ControlAddress != "http://env:8080" || c.LKGPath != "env-lkg.json" || c.AuditPath != "env-audit.jsonl" {
		t.Fatalf("blank values must not overwrite the environment: %+v", c)
	}
}

// TestApplyArgsRejectsBadPort: a malformed flag is a caller mistake. Node turns
// it into NaN and hands that to the port selector; failing loudly is better than
// binding the default port and hiding it.
func TestApplyArgsRejectsBadPort(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"abc", "", "0", "-1", "65536", "80.5", "9000x"} {
		c := &Config{Port: 8090}
		if err := applyArgs(c, []string{"--port=" + raw}); err == nil {
			t.Errorf("applyArgs(--port=%s) succeeded, want an error", raw)
		}
		if c.Port != 8090 {
			t.Errorf("applyArgs(--port=%s) still changed Port to %d", raw, c.Port)
		}
	}
}

// TestLoadWithArgsFlagWinsOverEnvironment is the precedence contract, matching
// the Node Gateway's `argument("x") ?? process.env.X`.
func TestLoadWithArgsFlagWinsOverEnvironment(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("PLATFORM_ROOT", t.TempDir()) // no .env to interfere
	t.Setenv("GATEWAY_PORT", "8000")
	t.Setenv("GATEWAY_CONTROL_ADDRESS", "http://env:8080")
	t.Setenv("GATEWAY_LKG_PATH", "env-lkg.json")
	t.Setenv("GATEWAY_AUDIT_PATH", "env-audit.jsonl")

	// Without flags the environment is used, which is the behaviour that already
	// worked.
	fromEnv, err := LoadWithArgs(nil)
	if err != nil {
		t.Fatalf("LoadWithArgs(nil): %v", err)
	}
	if fromEnv.Port != 8000 || fromEnv.ControlAddress != "http://env:8080" ||
		fromEnv.LKGPath != "env-lkg.json" || fromEnv.AuditPath != "env-audit.jsonl" {
		t.Fatalf("environment not honoured: %+v", fromEnv)
	}

	// With flags the flags win — this is what the Node invocation
	// `node dist/main.js --port=9000` does and what Go used to ignore.
	fromFlags, err := LoadWithArgs([]string{
		"--port=9002", "--control", "http://flag:9", "--lkg=/tmp/l.json", "--audit", "/tmp/a.jsonl",
	})
	if err != nil {
		t.Fatalf("LoadWithArgs(flags): %v", err)
	}
	if fromFlags.Port != 9002 {
		t.Errorf("Port = %d, want the flag's 9002 (not the environment's 8000)", fromFlags.Port)
	}
	if fromFlags.ControlAddress != "http://flag:9" {
		t.Errorf("ControlAddress = %q, want the flag's http://flag:9", fromFlags.ControlAddress)
	}
	if fromFlags.LKGPath != "/tmp/l.json" {
		t.Errorf("LKGPath = %q, want the flag's /tmp/l.json", fromFlags.LKGPath)
	}
	if fromFlags.AuditPath != "/tmp/a.jsonl" {
		t.Errorf("AuditPath = %q, want the flag's /tmp/a.jsonl", fromFlags.AuditPath)
	}
}

// TestLoadWithArgsValidatesTheOverride pins that the override goes through the
// same validation as any other value: a port the environment could never supply
// must not slip in through the command line.
func TestLoadWithArgsValidatesTheOverride(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("PLATFORM_ROOT", t.TempDir())

	if _, err := LoadWithArgs([]string{"--port=70000"}); err == nil {
		t.Fatal("LoadWithArgs accepted --port=70000, want a validation error")
	}
}
