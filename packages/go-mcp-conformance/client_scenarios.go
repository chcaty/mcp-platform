package mcpconformance

import (
	"context"
	"slices"
)

type clientScenarioRunner func(context.Context, ClientProcess, string) []Check

// The runner registry is also the source of implementation coverage. Exact
// names prevent an unknown auth/iss-* name from launching a different fixture.
var clientScenarioRunners = makeClientScenarioRunners()

func makeClientScenarioRunners() map[string]clientScenarioRunner {
	runners := map[string]clientScenarioRunner{
		"tools_call": func(ctx context.Context, process ClientProcess, version string) []Check {
			return RunClientToolsCall(ctx, version, process)
		},
		"initialize": func(ctx context.Context, process ClientProcess, version string) []Check {
			return RunClientInitialize(ctx, version, process)
		},
		"sse-retry": func(ctx context.Context, process ClientProcess, _ string) []Check {
			return RunClientSSERetry(ctx, process)
		},
		"elicitation-sep1034-client-defaults": func(ctx context.Context, process ClientProcess, _ string) []Check {
			return RunClientElicitationDefaults(ctx, process)
		},
		"request-metadata": func(ctx context.Context, process ClientProcess, _ string) []Check {
			return RunClientRequestMetadata(ctx, process)
		},
		"http-standard-headers": func(ctx context.Context, process ClientProcess, _ string) []Check {
			return RunClientStandardHeaders(ctx, process)
		},
		"http-custom-headers": func(ctx context.Context, process ClientProcess, _ string) []Check {
			return RunClientCustomHeaders(ctx, process)
		},
		"http-invalid-tool-headers": func(ctx context.Context, process ClientProcess, _ string) []Check {
			return RunClientInvalidToolHeaders(ctx, process)
		},
		"sep-2322-client-request-state": func(ctx context.Context, process ClientProcess, _ string) []Check { return RunClientMRTR(ctx, process) },
		"json-schema-ref-no-deref": func(ctx context.Context, process ClientProcess, _ string) []Check {
			return RunClientNoNetworkRef(ctx, process)
		},
		"json-schema-2020-12-preservation": func(ctx context.Context, process ClientProcess, version string) []Check {
			return RunClientJSONSchema2020(ctx, process, version)
		},
		"auth/authorization-server-migration": func(ctx context.Context, process ClientProcess, _ string) []Check {
			return RunClientAuthMigration(ctx, process)
		},
		"auth/wif-jwt-bearer": func(ctx context.Context, process ClientProcess, version string) []Check {
			return RunClientWIF(ctx, process, version)
		},
		"auth/enterprise-managed-authorization": func(ctx context.Context, process ClientProcess, version string) []Check {
			return RunClientEnterpriseAuthorization(ctx, process, version)
		},
	}
	for name := range authMetadataConfigs {
		runners[name] = func(ctx context.Context, process ClientProcess, version string) []Check {
			return RunClientAuthMetadata(ctx, version, name, process)
		}
	}
	for _, name := range []string{"auth/client-credentials-basic", "auth/client-credentials-jwt"} {
		runners[name] = func(ctx context.Context, process ClientProcess, version string) []Check {
			return RunClientCredentials(ctx, process, version, name)
		}
	}
	for _, name := range []string{authBackcompatMetadata, authBackcompatFallback} {
		runners[name] = func(ctx context.Context, process ClientProcess, _ string) []Check {
			return RunClientAuthBackcompat(ctx, process, name)
		}
	}
	for _, name := range []string{"sep-2640-client-no-prefetch", "sep-2640-client-verify-digest", "sep-2640-client-verify-size", "sep-2640-client-verify-frontmatter"} {
		runners[name] = func(ctx context.Context, process ClientProcess, version string) []Check {
			return RunClientSkills(ctx, process, version, name)
		}
	}
	return runners
}

func ClientScenarioNames() []string {
	names := make([]string, 0, len(clientScenarioRunners))
	for name := range clientScenarioRunners {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func HasClientScenario(name string) bool { return clientScenarioRunners[name] != nil }

// RunClientScenario dispatches only exact registered names and checks the
// upstream protocol scope before starting an external client process.
func RunClientScenario(ctx context.Context, process ClientProcess, version, name string) []Check {
	runner := clientScenarioRunners[name]
	if runner == nil || !ScenarioApplicable("client", name, version) {
		return []Check{failure("scenario", "Scenario", "Run client conformance scenario", "unknown scenario or unsupported protocol revision")}
	}
	return runner(ctx, process, version)
}
