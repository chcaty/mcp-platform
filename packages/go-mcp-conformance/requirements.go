package mcpconformance

import (
	"slices"
	"strings"
)

// ReferenceCommit pins the official conformance source used to port the
// scenario checks and requirement catalogs below.
const ReferenceCommit = "c37eec888e1c6ff140af79987a40008548b7cc5f"

var requiredServerScenarios = map[string]string{
	"2025-11-25": `server-initialize logging-set-level ping completion-complete
tools-list tools-call-simple-text tools-call-image tools-call-audio
tools-call-embedded-resource tools-call-mixed-content tools-call-with-logging
tools-call-error tools-call-with-progress tools-call-sampling tools-call-elicitation
elicitation-sep1034-defaults server-sse-multiple-streams elicitation-sep1330-enums
resources-list resources-read-text resources-read-binary resources-templates-read
resources-subscribe resources-unsubscribe prompts-list prompts-get-simple
prompts-get-with-args prompts-get-embedded-resource prompts-get-with-image
dns-rebinding-protection`,
	"2026-07-28": `server-stateless completion-complete tools-list
tools-call-simple-text tools-call-image tools-call-audio tools-call-embedded-resource
tools-call-mixed-content tools-call-error tools-call-with-progress
server-sse-multiple-streams resources-list resources-read-text resources-read-binary
resources-templates-read sep-2164-resource-not-found prompts-list
prompts-get-simple prompts-get-with-args prompts-get-embedded-resource
prompts-get-with-image dns-rebinding-protection caching
input-required-result-basic-elicitation input-required-result-basic-sampling
input-required-result-basic-list-roots input-required-result-request-state
input-required-result-multiple-input-requests input-required-result-multi-round
input-required-result-missing-input-response input-required-result-non-tool-request
input-required-result-result-type input-required-result-unsupported-methods
input-required-result-tampered-state input-required-result-capability-check
input-required-result-ignore-extra-params input-required-result-validate-input`,
}

var implementedServerScenarios = []string{
	"tools-list", "resources-list", "prompts-list",
	"resources-read-text", "resources-read-binary",
	"prompts-get-simple", "prompts-get-with-args", "tools-call-simple-text",
	"resources-templates-read", "prompts-get-embedded-resource",
	"prompts-get-with-image", "completion-complete",
	"tools-call-image", "tools-call-audio", "tools-call-embedded-resource",
	"tools-call-mixed-content", "tools-call-error",
	"ping", "logging-set-level", "resources-subscribe", "resources-unsubscribe",
	"server-initialize",
	"sep-2164-resource-not-found",
	"dns-rebinding-protection",
	"tools-call-with-progress",
	"tools-call-with-logging", "tools-call-sampling", "tools-call-elicitation",
	"elicitation-sep1034-defaults",
	"elicitation-sep1330-enums",
	"server-sse-multiple-streams",
	"caching",
	"input-required-result-basic-elicitation",
	"input-required-result-basic-sampling",
	"input-required-result-basic-list-roots",
	"input-required-result-request-state",
	"input-required-result-multiple-input-requests",
	"input-required-result-missing-input-response",
	"input-required-result-non-tool-request",
	"input-required-result-result-type",
	"input-required-result-unsupported-methods",
	"input-required-result-tampered-state",
	"input-required-result-capability-check",
	"input-required-result-ignore-extra-params",
	"input-required-result-validate-input",
	"input-required-result-multi-round",
	"server-stateless",
}

// Coverage reports exactly which required official server scenarios this Go
// port implements. A partial port must never be reported as full conformance.
type Coverage struct {
	ProtocolVersion string   `json:"protocolVersion"`
	Required        []string `json:"required"`
	Implemented     []string `json:"implemented"`
	// SafeInManager names the subset run against arbitrary production servers.
	SafeInManager []string          `json:"safeInManager"`
	Missing       []string          `json:"missing"`
	Complete      bool              `json:"complete"`
	NotScored     []ScenarioSupport `json:"notScored,omitempty"`
}

// ServerCoverage returns the frozen official server requirement set for a
// revision and the subset implemented by this package.
func ServerCoverage(version string) (Coverage, bool) {
	raw, ok := requiredServerScenarios[version]
	if !ok {
		return Coverage{}, false
	}
	required := strings.Fields(raw)
	coverage := Coverage{ProtocolVersion: version, Required: required,
		SafeInManager: []string{"tools-list", "resources-list", "prompts-list"}}
	for _, name := range required {
		if slices.Contains(implementedServerScenarios, name) {
			coverage.Implemented = append(coverage.Implemented, name)
		} else {
			coverage.Missing = append(coverage.Missing, name)
		}
	}
	coverage.Complete = len(coverage.Missing) == 0
	coverage.NotScored = unscoredCoverage(version, "server")
	return coverage, true
}
