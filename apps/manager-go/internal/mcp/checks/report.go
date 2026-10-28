package checks

import (
	"maps"
	"slices"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/jsonvalue"
)

// cloneConformanceReport keeps mutable check details private to the runner.
// The runner currently emits map[string]string checks; the JSON object case
// also supports reports populated by another producer.
func cloneConformanceReport(report contracts.McpConformanceReport) contracts.McpConformanceReport {
	cloned := report
	if report.ExitCode != nil {
		code := *report.ExitCode
		cloned.ExitCode = &code
	}
	cloned.Checks = slices.Clone(report.Checks)
	for index, check := range cloned.Checks {
		switch value := check.(type) {
		case map[string]string:
			cloned.Checks[index] = maps.Clone(value)
		case map[string]any:
			cloned.Checks[index] = jsonvalue.CloneMap(value)
		}
	}
	return cloned
}
