package mcpconformance

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

func TestPinnedRegistryScenarioCoverage(t *testing.T) {
	data, err := os.ReadFile("testdata/upstream-registry.json")
	if err != nil {
		t.Fatal(err)
	}
	var official registrySnapshot
	if err := json.Unmarshal(data, &official); err != nil {
		t.Fatal(err)
	}
	if official.Commit != "c37eec888e1c6ff140af79987a40008548b7cc5f" {
		t.Fatal("unexpected conformance commit", official.Commit)
	}
	for _, test := range []struct {
		role  string
		count int
	}{{"server", 65}, {"client", 48}, {"authorization-server", 3}} {
		coverage, ok := RegisteredCoverage(test.role)
		if !ok || len(coverage.Registered) != test.count || !coverage.Complete {
			t.Errorf("%s: registered=%d missing=%v complete=%v", test.role, len(coverage.Registered), coverage.Missing, coverage.Complete)
		}
		if !slices.Equal(coverage.Registered, official.Roles[test.role]) {
			t.Errorf("%s differs from the independent official registry", test.role)
		}
	}
	if !slices.Equal(ClientScenarioNames(), official.Roles["client"]) {
		t.Fatal("executable client runners differ from official registry")
	}
}

func TestScenarioVersionScope(t *testing.T) {
	for _, test := range []struct {
		name, version string
		want          bool
	}{
		{"initialize", "2026-07-28", false},
		{"initialize", "2025-11-25", true},
		{"auth/iss-invented", "2026-07-28", false},
		{"auth/2025-03-26-oauth-endpoint-fallback", "2025-11-25", false},
		{"auth/2025-03-26-oauth-endpoint-fallback", "2025-03-26", true},
		{"tools_call", "future", false},
	} {
		if got := ScenarioApplicable("client", test.name, test.version); got != test.want {
			t.Errorf("%s/%s=%v, want %v", test.name, test.version, got, test.want)
		}
	}
}
