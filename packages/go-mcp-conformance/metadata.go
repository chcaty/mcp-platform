package mcpconformance

import "strings"

// The references below mirror the individual checks at ReferenceCommit.
// They are result metadata, not a claim that unimplemented scenarios passed.
func applyOfficialMetadata(check *Check) {
	const spec = "https://modelcontextprotocol.io/specification/2025-06-18/"
	switch check.ID {
	case "server-initialize":
		check.SpecReferences = []SpecReference{{ID: "MCP-Initialize", URL: spec + "basic/lifecycle#initialization"}}
	case "tool-add-numbers":
		check.SpecReferences = []SpecReference{{ID: "MCP-Tools", URL: spec + "server/tools#calling-tools"}}
	case "mcp-client-initialization", "server-info":
		check.SpecReferences = []SpecReference{{ID: "MCP-Lifecycle", URL: spec + "basic/lifecycle"}}
	case "sep-2575-http-client-sends-version-header", "sep-2575-client-populates-meta", "sep-2575-client-sends-client-info", "sep-2575-http-version-header-matches-meta", "sep-2575-client-declares-roots-capability", "sep-2575-client-declares-sampling-capability", "sep-2575-client-declares-elicitation-capability", "sep-2575-client-retry-supported-version":
		check.SpecReferences = []SpecReference{{ID: "SEP-2575", URL: "https://modelcontextprotocol.io/specification/draft/basic/index#meta"}}
	case "sep-2243-client-includes-standard-headers":
		check.SpecReferences = []SpecReference{{ID: "SEP-2243-Standard-Headers", URL: "https://modelcontextprotocol.io/specification/draft/basic/transports#standard-mcp-request-headers"}}
	case "sep-2243-client-supports-custom-headers", "sep-2243-client-mirrors-designated-params", "sep-2243-client-encode-values", "sep-2243-client-base64-unsafe", "sep-2243-client-omit-null":
		check.SpecReferences = []SpecReference{{ID: "SEP-2243-Custom-Headers", URL: "https://modelcontextprotocol.io/specification/draft/basic/transports#custom-headers-from-tool-parameters"}}
	case "sep-2243-client-reject-invalid-tool", "sep-2243-x-mcp-header-not-empty", "sep-2243-x-mcp-header-charset", "sep-2243-x-mcp-header-unique", "sep-2243-x-mcp-header-primitive-only":
		check.SpecReferences = []SpecReference{{ID: "SEP-2243-x-mcp-header", URL: "https://modelcontextprotocol.io/specification/draft/server/tools#x-mcp-header"}}
	case "sep-2322-client-request-state-echoed", "sep-2322-client-jsonrpc-id-different", "sep-2322-client-no-state-omitted", "sep-2322-client-parallel-isolation", "sep-2322-default-result-type-complete":
		check.SpecReferences = []SpecReference{{ID: "SEP-2322-MRTR", URL: "https://modelcontextprotocol.io/specification/draft/basic/utilities/mrtr"}}
	case "authorization-server-metadata", "authorization-server-metadata-wrong-path", "prm-pathbased-requested", "prm-priority-order":
		check.SpecReferences = []SpecReference{{ID: "MCP-OAuth-Discovery", URL: "https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization"}}
	case "client-registration", "sep-837-application-type-present", "cimd-client-id-used", "pre-registration-auth":
		check.SpecReferences = []SpecReference{{ID: "MCP-Client-Registration", URL: "https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization/client-registration"}}
	case "authorization-request", "token-request", "pkce-code-challenge-sent", "pkce-s256-method-used", "pkce-code-verifier-sent", "pkce-verifier-matches-challenge", "token-endpoint-auth-method":
		check.SpecReferences = []SpecReference{{ID: "MCP-OAuth", URL: "https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization"}}
	case "resource-parameter-in-authorization", "resource-parameter-in-token", "resource-parameter-valid-uri", "resource-parameter-consistency", "resource-parameter-matches-prm", "resource-mismatch-rejected":
		check.SpecReferences = []SpecReference{{ID: "RFC-8707", URL: "https://www.rfc-editor.org/rfc/rfc8707"}}
	case "scope-from-www-authenticate", "scope-from-scopes-supported", "scope-omitted-when-undefined", "scope-step-up-initial", "scope-step-up-escalation", "scope-retry-auth-attempt", "scope-retry-limit", "sep-2350-scope-union-on-reauth":
		check.SpecReferences = []SpecReference{{ID: "MCP-Scope-Selection", URL: "https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization"}}
	case "sep-2207-client-metadata-grant-types", "sep-2207-offline-access-requested", "sep-2207-offline-access-not-requested":
		check.SpecReferences = []SpecReference{{ID: "SEP-2207", URL: "https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization"}}
	case "sep-2352-reregister-on-as-change", "sep-2352-no-reuse-on-as-change", "sep-2352-no-cross-as-credential-reuse":
		check.SpecReferences = []SpecReference{{ID: "SEP-2352", URL: "https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization/client-registration#authorization-server-binding"}}
	case "sep-2468-client-compare-iss-supported", "sep-2468-client-proceed-no-iss", "sep-2468-client-reject-missing-iss", "sep-2468-client-compare-iss-unadvertised", "sep-2468-client-no-normalization", "sep-2468-client-validate-metadata-issuer":
		check.SpecReferences = []SpecReference{{ID: "RFC-9207", URL: "https://www.rfc-editor.org/rfc/rfc9207"}}
	case "sep-2106-no-network-ref-deref":
		check.SpecReferences = []SpecReference{{ID: "SEP-2106", URL: "https://modelcontextprotocol.io/seps/2106-json-schema-2020-12#security-implications"}}
	case "client-sse-graceful-reconnect", "client-sse-retry-timing", "client-sse-last-event-id":
		check.SpecReferences = []SpecReference{{ID: "SEP-1699", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/issues/1699"}}
	case "client-elicitation-sep1034-general", "client-elicitation-sep1034-string-default", "client-elicitation-sep1034-integer-default", "client-elicitation-sep1034-number-default", "client-elicitation-sep1034-enum-default", "client-elicitation-sep1034-boolean-default":
		check.SpecReferences = []SpecReference{{ID: "SEP-1034", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/issues/1034"}}
	case "server-session-id-visible-ascii":
		check.SpecReferences = []SpecReference{{ID: "MCP-Session-Management", URL: "https://modelcontextprotocol.io/specification/2025-11-25/basic/transports#session-management"}}
	case "tools-list":
		check.SpecReferences = []SpecReference{{ID: "MCP-Tools-List", URL: spec + "server/tools#listing-tools"}}
	case "tools-call-simple-text", "tools-call-image", "tools-call-audio", "tools-call-embedded-resource", "tools-call-mixed-content":
		check.SpecReferences = []SpecReference{{ID: "MCP-Tools-Call", URL: spec + "server/tools#calling-tools"}}
	case "tools-call-error":
		check.SpecReferences = []SpecReference{{ID: "MCP-Error-Handling", URL: spec + "basic/lifecycle"}}
	case "resources-list":
		check.SpecReferences = []SpecReference{{ID: "MCP-Resources-List", URL: spec + "server/resources#listing-resources"}}
	case "resources-read-text", "resources-read-binary":
		check.SpecReferences = []SpecReference{{ID: "MCP-Resources-Read", URL: spec + "server/resources#reading-resources"}}
	case "resources-templates-read":
		check.SpecReferences = []SpecReference{{ID: "MCP-Resources-Templates", URL: spec + "server/resources#resource-templates"}}
	case "prompts-list":
		check.SpecReferences = []SpecReference{{ID: "MCP-Prompts-List", URL: spec + "server/prompts#listing-prompts"}}
	case "prompts-get-simple", "prompts-get-with-args":
		check.SpecReferences = []SpecReference{{ID: "MCP-Prompts-Get", URL: spec + "server/prompts#getting-prompts"}}
	case "prompts-get-embedded-resource":
		check.SpecReferences = []SpecReference{{ID: "MCP-Prompts-Embedded-Resources", URL: spec + "server/prompts#embedded-resources"}}
	case "prompts-get-with-image":
		check.SpecReferences = []SpecReference{{ID: "MCP-Prompts-Image", URL: spec + "server/prompts#image-content"}}
	case "completion-complete":
		check.SpecReferences = []SpecReference{{ID: "MCP-Completion", URL: spec + "server/utilities/completion"}}
	case "ping":
		check.SpecReferences = []SpecReference{{ID: "MCP-Ping", URL: spec + "basic/utilities/ping"}}
	case "logging-set-level":
		check.SpecReferences = []SpecReference{{ID: "MCP-Logging", URL: spec + "server/utilities/logging"}}
	case "resources-subscribe", "resources-unsubscribe":
		check.SpecReferences = []SpecReference{{ID: "MCP-Resources-Subscribe", URL: spec + "server/resources#resource-subscriptions"}}
	case "sep-2164-no-empty-contents", "sep-2164-error-code", "sep-2164-data-uri":
		check.SpecReferences = []SpecReference{{ID: "SEP-2164", URL: "https://modelcontextprotocol.io/specification/draft/server/resources#error-handling"}}
	case "localhost-host-rebinding-rejected", "localhost-host-valid-accepted":
		check.SpecReferences = []SpecReference{
			{ID: "MCP-DNS-Rebinding-Protection", URL: "https://modelcontextprotocol.io/specification/2025-11-25/basic/security_best_practices#local-mcp-server-compromise"},
			{ID: "MCP-Transport-Security", URL: "https://modelcontextprotocol.io/specification/2025-11-25/basic/transports#security-warning"},
		}
	case "tools-call-with-progress":
		check.SpecReferences = []SpecReference{{ID: "MCP-Progress", URL: spec + "server/utilities/progress"}}
	case "server-sse-multiple-streams-session", "server-accepts-multiple-post-streams", "server-sse-streams-functional", "server-sse-multiple-streams-error":
		check.SpecReferences = []SpecReference{{ID: "SEP-1699", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/issues/1699"}}
	case "sep-2549-tools-list-caching-hints", "sep-2549-prompts-list-caching-hints", "sep-2549-resources-list-caching-hints", "sep-2549-resources-templates-list-caching-hints", "sep-2549-resources-read-caching-hints", "sep-2549-ttl-non-negative", "sep-2549-cache-scope-valid":
		check.SpecReferences = []SpecReference{{ID: "MCP-Caching", URL: "https://modelcontextprotocol.io/specification/draft/server/utilities/caching"}, {ID: "SEP-2549", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/pull/2549"}}
	case "sep-2575-request-meta-invalid-missing-meta", "sep-2575-request-meta-invalid-missing-protocol-version", "sep-2575-request-meta-invalid-missing-client-capabilities", "sep-2575-http-server-meta-invalid-400", "sep-2575-request-meta-client-info-optional", "sep-2575-server-implements-discover", "sep-2575-server-identifies-in-result-meta", "sep-2575-server-declares-prompts-in-discover", "sep-2575-discover-capabilities-match-handlers", "sep-2575-server-unsupported-version-error", "sep-2575-http-server-unsupported-version-400", "sep-2575-http-server-header-mismatch-400":
		check.SpecReferences = []SpecReference{{ID: "SEP-2575", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/pull/2575"}}
	case "sep-2575-http-server-method-not-found-404-initialize", "sep-2575-http-server-method-not-found-404-ping", "sep-2575-http-server-method-not-found-404-logging-setlevel", "sep-2575-http-server-method-not-found-404-resources-subscribe", "sep-2575-http-server-method-not-found-404-resources-unsubscribe", "sep-2575-http-server-method-not-found-404", "sep-2575-http-server-error-jsonrpc-id":
		check.SpecReferences = []SpecReference{{ID: "SEP-2575", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/pull/2575"}}
	case "sep-2575-server-rejects-undeclared-capability", "sep-2575-missing-capability-http-400":
		check.SpecReferences = []SpecReference{{ID: "SEP-2575", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/pull/2575"}}
	case "sep-2575-http-server-no-independent-requests-on-stream", "sep-2575-server-no-log-without-loglevel", "sep-2575-server-sends-subscription-ack", "sep-2575-server-tags-subscription-id", "sep-2575-server-honors-notification-filter", "sep-2575-server-sends-prompts-list-changed-on-subscription", "sep-2575-server-sends-tools-list-changed-on-subscription":
		check.SpecReferences = []SpecReference{{ID: "SEP-2575", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/pull/2575"}}
	case "sep-2322-elicitation-incomplete", "sep-2322-elicitation-complete", "sep-2322-sampling-incomplete", "sep-2322-sampling-complete", "sep-2322-list-roots-incomplete", "sep-2322-list-roots-complete":
		check.SpecReferences = []SpecReference{{ID: "SEP-2322", URL: "https://modelcontextprotocol.io/specification/draft/basic/utilities/mrtr"}}
	case "sep-2322-request-state-incomplete", "sep-2322-request-state-complete", "sep-2322-multiple-inputs-incomplete", "sep-2322-multiple-inputs-complete":
		check.SpecReferences = []SpecReference{{ID: "SEP-2322", URL: "https://modelcontextprotocol.io/specification/draft/basic/utilities/mrtr"}}
	case "sep-2322-missing-response-rerequests", "sep-2322-non-tool-incomplete", "sep-2322-non-tool-complete", "sep-2322-result-type-included", "sep-2322-not-on-unsupported-requests":
		check.SpecReferences = []SpecReference{{ID: "SEP-2322", URL: "https://modelcontextprotocol.io/specification/draft/basic/utilities/mrtr"}}
	case "sep-2322-reject-tampered-state", "sep-2322-respect-client-capabilities", "sep-2322-ignore-unexpected-params", "sep-2322-validate-input-responses", "sep-2322-error-on-protocol-error":
		check.SpecReferences = []SpecReference{{ID: "SEP-2322", URL: "https://modelcontextprotocol.io/specification/draft/basic/utilities/mrtr"}}
	case "sep-2322-multi-round-r1", "sep-2322-multi-round-r2", "sep-2322-multi-round-r3":
		check.SpecReferences = []SpecReference{{ID: "SEP-2322", URL: "https://modelcontextprotocol.io/specification/draft/basic/utilities/mrtr"}}
	case "tools-call-with-logging":
		check.SpecReferences = []SpecReference{{ID: "MCP-Logging", URL: spec + "server/utilities/logging"}}
	case "tools-call-sampling":
		check.SpecReferences = []SpecReference{{ID: "MCP-Sampling", URL: spec + "server/utilities/sampling"}}
	case "tools-call-elicitation":
		check.SpecReferences = []SpecReference{{ID: "MCP-Elicitation", URL: spec + "server/utilities/elicitation"}}
	case "elicitation-sep1034-general", "elicitation-sep1034-string-default", "elicitation-sep1034-integer-default", "elicitation-sep1034-number-default", "elicitation-sep1034-enum-default", "elicitation-sep1034-boolean-default":
		check.SpecReferences = []SpecReference{{ID: "SEP-1034", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/issues/1034"}}
	case "elicitation-sep1330-general", "elicitation-sep1330-untitled-single", "elicitation-sep1330-titled-single", "elicitation-sep1330-legacy-enumnames", "elicitation-sep1330-untitled-multi", "elicitation-sep1330-titled-multi":
		check.SpecReferences = []SpecReference{{ID: "SEP-1330", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/issues/1330"}}
	case "tools-name-format":
		check.SpecReferences = []SpecReference{
			{ID: "MCP-Tool-Names", URL: "https://modelcontextprotocol.io/specification/2025-11-25/server/tools#tool-names"},
			{ID: "MCP-Tool-Names-Draft", URL: "https://modelcontextprotocol.io/specification/draft/server/tools#tool-names"},
			{ID: "SEP-986-History", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/issues/986"},
			{ID: "SEP-986-Spec-Integration", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/pull/1603"},
		}
	case "tools-list-deterministic-order":
		check.SpecReferences = []SpecReference{{ID: "MCP-Tools-Deterministic-Order", URL: "https://modelcontextprotocol.io/specification/2026-07-28/server/tools#capabilities"}}
		check.Source = &CheckSource{IntroducedIn: "2026-07-28"}
	default:
		switch {
		case strings.HasPrefix(check.ID, "tasks-"), strings.HasPrefix(check.ID, "sep-2663-"):
			check.SpecReferences = []SpecReference{{ID: "SEP-2663", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/pull/2663"}}
		case strings.HasPrefix(check.ID, "sep-1932-"):
			check.SpecReferences = []SpecReference{{ID: "SEP-1932", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/pull/1932"}}
		case strings.HasPrefix(check.ID, "wif-"):
			check.SpecReferences = []SpecReference{{ID: "SEP-1933", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/pull/1933"}}
		case strings.HasPrefix(check.ID, "client-credentials-"):
			check.SpecReferences = []SpecReference{{ID: "SEP-1046-Client-Credentials", URL: "https://github.com/modelcontextprotocol/ext-auth/blob/main/specification/draft/oauth-client-credentials.mdx"}}
		case strings.HasPrefix(check.ID, "complete-flow-"):
			check.SpecReferences = []SpecReference{{ID: "SEP-990-Enterprise-Managed-OAuth", URL: "https://github.com/modelcontextprotocol/ext-auth/blob/main/specification/draft/enterprise-managed-authorization.mdx"}}
		case strings.HasPrefix(check.ID, "json-schema-2020-12-"):
			check.SpecReferences = []SpecReference{{ID: "SEP-1613", URL: "https://github.com/modelcontextprotocol/specification/pull/655"}}
		case strings.HasPrefix(check.ID, "sep-2106-"):
			check.SpecReferences = []SpecReference{{ID: "SEP-2106", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/pull/2106"}}
		case strings.HasPrefix(check.ID, "sep-2243-"):
			check.SpecReferences = []SpecReference{{ID: "SEP-2243", URL: "https://modelcontextprotocol.io/specification/2026-07-28/basic/transports"}}
		case strings.HasPrefix(check.ID, "sep-2640-"):
			check.SpecReferences = []SpecReference{{ID: "SEP-2640", URL: "https://modelcontextprotocol.io/seps/2640-skills-extension"}}
		}
	}
}
