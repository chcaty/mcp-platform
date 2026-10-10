package mcpconformance

import "testing"

func TestFrozenClientCoverageExposesMissingRole(t *testing.T) {
	for version, expected := range map[string]struct{ required, implemented int }{"2025-11-25": {18, 18}, "2026-07-28": {32, 32}} {
		coverage, ok := ClientCoverage(version)
		if !ok || coverage.Complete != (expected.required == expected.implemented) || len(coverage.Required) != expected.required || len(coverage.Missing) != expected.required-expected.implemented || len(coverage.Implemented) != expected.implemented {
			t.Fatalf("%s client coverage = %+v", version, coverage)
		}
	}
	if _, ok := ClientCoverage("2025-03-26"); ok {
		t.Fatal("unexpected frozen 2025-03-26 client requirements")
	}
}
