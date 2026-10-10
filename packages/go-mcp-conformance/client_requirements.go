package mcpconformance

import "strings"

// The frozen client-role requirements are recorded even before their Go
// scenario implementations exist. This prevents a server-only report from
// being interpreted as coverage of the official conformance suite.
var requiredClientScenarios = map[string]string{
	"2025-11-25": `initialize tools_call elicitation-sep1034-client-defaults sse-retry
auth/metadata-default auth/metadata-var1 auth/metadata-var2 auth/metadata-var3
auth/basic-cimd auth/scope-from-www-authenticate auth/scope-from-scopes-supported
auth/scope-omitted-when-undefined auth/scope-step-up auth/scope-retry-limit
auth/token-endpoint-auth-basic auth/token-endpoint-auth-post
auth/token-endpoint-auth-none auth/pre-registration`,
	"2026-07-28": `tools_call request-metadata
auth/metadata-default auth/metadata-var1 auth/metadata-var2 auth/metadata-var3
auth/basic-cimd auth/scope-from-www-authenticate auth/scope-from-scopes-supported
auth/scope-omitted-when-undefined auth/scope-step-up auth/scope-retry-limit
auth/token-endpoint-auth-basic auth/token-endpoint-auth-post
auth/token-endpoint-auth-none auth/pre-registration auth/resource-mismatch
auth/offline-access-scope auth/offline-access-not-supported
auth/authorization-server-migration auth/iss-supported auth/iss-not-advertised
auth/iss-supported-missing auth/iss-wrong-issuer auth/iss-unexpected
auth/iss-normalized auth/metadata-issuer-mismatch sep-2322-client-request-state
http-standard-headers http-custom-headers http-invalid-tool-headers
json-schema-ref-no-deref`,
}

// ClientCoverage enumerates the official client-role requirements. No client
// role scenario is claimed implemented until the Go runner can drive a target
// client against its own fixture server and assert the observable behavior.
func ClientCoverage(version string) (Coverage, bool) {
	raw, ok := requiredClientScenarios[version]
	if !ok {
		return Coverage{}, false
	}
	required := strings.Fields(raw)
	coverage := Coverage{ProtocolVersion: version, Required: required, Implemented: []string{}, SafeInManager: []string{}, Missing: []string{}}
	for _, name := range required {
		if HasClientScenario(name) {
			coverage.Implemented = append(coverage.Implemented, name)
		} else {
			coverage.Missing = append(coverage.Missing, name)
		}
	}
	coverage.Complete = len(coverage.Missing) == 0
	coverage.NotScored = unscoredCoverage(version, "client")
	return coverage, true
}
