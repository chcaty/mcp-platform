package mcpconformance

// ScenarioSupport reports frozen, unscored upstream scenarios separately from
// required coverage. Optional extensions remain visible even though they do
// not affect the conformance pass rate.
type ScenarioSupport struct {
	Scenario    string `json:"scenario"`
	Leg         string `json:"leg"`
	Reason      string `json:"reason"`
	Implemented bool   `json:"implemented"`
}

var frozenUnscored2026 = []ScenarioSupport{
	{"auth/client-credentials-jwt", "client", "extension", true},
	{"auth/client-credentials-basic", "client", "extension", true},
	{"auth/enterprise-managed-authorization", "client", "extension", true},
	{"auth/dpop", "client", "extension", true},
	{"auth/dpop-nonce", "client", "extension", true},
	{"auth/wif-jwt-bearer", "client", "extension", true},
	{"json-schema-2020-12-preservation", "client", "added-after-release", true},
	{"tasks-lifecycle", "server", "extension", true},
	{"tasks-capability-negotiation", "server", "extension", true},
	{"tasks-wire-fields", "server", "extension", true},
	{"tasks-request-state-removal", "server", "extension", true},
	{"tasks-mrtr-input", "server", "extension", true},
	{"tasks-request-headers", "server", "extension", true},
	{"tasks-dispatch-and-envelope", "server", "extension", true},
	{"tasks-status-notifications", "server", "extension", true},
	{"tasks-required-task-error", "server", "extension", true},
	{"tasks-mrtr-composition", "server", "extension", true},
	{"json-schema-2020-12", "server", "pending", true},
	{"http-header-validation", "server", "pending", true},
	{"http-custom-header-server-validation", "server", "pending", true},
}

func unscoredCoverage(version, leg string) []ScenarioSupport {
	result := []ScenarioSupport{}
	if version != "2026-07-28" {
		return result
	}
	for _, item := range frozenUnscored2026 {
		if item.Leg == leg {
			result = append(result, item)
		}
	}
	return result
}
