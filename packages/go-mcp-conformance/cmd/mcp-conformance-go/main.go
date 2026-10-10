package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/mcp-platform/mcpconformance"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type report struct {
	ProtocolVersion string                   `json:"protocolVersion"`
	Checks          []mcpconformance.Check   `json:"checks"`
	Coverage        *mcpconformance.Coverage `json:"coverage,omitempty"`
	ClientCoverage  *mcpconformance.Coverage `json:"clientCoverage,omitempty"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("mcp-conformance-go", flag.ContinueOnError)
	flags.SetOutput(errOut)
	endpoint := flags.String("url", "", "Streamable HTTP MCP server URL")
	protocol := flags.String("protocol-version", "2026-07-28", "requested MCP protocol version; supports 2025-03-26 and newer")
	fixtures := flags.Bool("fixtures", false, "run official fixed-fixture scenarios; only for dedicated test servers")
	extensions := flags.Bool("extensions", false, "run implemented unscored extension scenarios; only for dedicated test servers")
	timeout := flags.Duration("timeout", 120*time.Second, "overall test timeout")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *endpoint == "" {
		fmt.Fprintln(errOut, "-url is required")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "mcp-conformance-go", Version: "0.1.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: *endpoint, DisableStandaloneSSE: true},
		&mcp.ClientSessionOptions{ProtocolVersion: *protocol})
	if err != nil {
		fmt.Fprintf(errOut, "MCP connection failed: %v\n", err)
		return 2
	}
	defer session.Close()
	version := *protocol
	if initialized := session.InitializeResult(); initialized != nil && initialized.ProtocolVersion != "" {
		version = initialized.ProtocolVersion
	}
	checks := mcpconformance.RunInventory(ctx, session, version)
	checks = append(checks, mcpconformance.RunSSEMultipleStreams(ctx, *endpoint, version, nil)...)
	checks = append(checks, mcpconformance.RunDNSRebinding(ctx, *endpoint, version, nil)...)
	if version >= "2026-07-28" {
		checks = append(checks, mcpconformance.RunStatelessCore(ctx, *endpoint, version, nil)...)
		checks = append(checks, mcpconformance.RunStatelessRemovedMethods(ctx, *endpoint, version, nil)...)
		checks = append(checks, mcpconformance.RunNotFound(ctx, session)...)
		checks = append(checks, mcpconformance.RunCaching(ctx, *endpoint, version, nil)...)
	}
	if version < "2026-07-28" {
		checks = append(checks, mcpconformance.RunLegacyInitialize(ctx, *endpoint, version, nil)...)
	}
	if *fixtures {
		checks = append(checks, mcpconformance.RunFixtures(ctx, session)...)
		checks = append(checks, mcpconformance.RunProgress(ctx, *endpoint, version, nil))
		if version >= "2026-07-28" {
			checks = append(checks, mcpconformance.RunStatelessCapability(ctx, *endpoint, version, nil)...)
			checks = append(checks, mcpconformance.RunStatelessResponseStreams(ctx, *endpoint, version, nil)...)
			checks = append(checks, mcpconformance.RunStatelessSubscriptions(ctx, *endpoint, version, nil)...)
			checks = append(checks, mcpconformance.RunMRTRBasic(ctx, *endpoint, version, nil)...)
			checks = append(checks, mcpconformance.RunMRTRState(ctx, *endpoint, version, nil)...)
			checks = append(checks, mcpconformance.RunMRTRMultipleInputs(ctx, *endpoint, version, nil)...)
			checks = append(checks,
				mcpconformance.RunMRTRMissingResponse(ctx, *endpoint, version, nil),
				mcpconformance.RunMRTRResultType(ctx, *endpoint, version, nil),
				mcpconformance.RunMRTRUnsupportedMethods(ctx, *endpoint, version, nil))
			checks = append(checks, mcpconformance.RunMRTRNonTool(ctx, *endpoint, version, nil)...)
			checks = append(checks,
				mcpconformance.RunMRTRTamperedState(ctx, *endpoint, version, nil),
				mcpconformance.RunMRTRCapability(ctx, *endpoint, version, nil),
				mcpconformance.RunMRTRExtraParams(ctx, *endpoint, version, nil))
			checks = append(checks, mcpconformance.RunMRTRValidateInput(ctx, *endpoint, version, nil)...)
			checks = append(checks, mcpconformance.RunMRTRMultiRound(ctx, *endpoint, version, nil)...)
		}
		if version < "2026-07-28" {
			checks = append(checks, mcpconformance.RunSessionLifecycle(ctx, *endpoint, version, nil)...)
			if version >= "2025-11-25" {
				checks = append(checks, mcpconformance.RunSSEPolling(ctx, *endpoint, version, nil)...)
			}
			checks = append(checks, mcpconformance.RunLegacyFixtures(ctx, session)...)
			checks = append(checks,
				mcpconformance.RunLegacyLogging(ctx, *endpoint, version, nil),
				mcpconformance.RunLegacySampling(ctx, *endpoint, version, nil),
				mcpconformance.RunLegacyElicitation(ctx, *endpoint, version, nil))
			checks = append(checks, mcpconformance.RunLegacyElicitationDefaults(ctx, *endpoint, version, nil)...)
			checks = append(checks, mcpconformance.RunLegacyElicitationEnums(ctx, *endpoint, version, nil)...)
		}
	}
	if *extensions && version >= "2026-07-28" {
		checks = append(checks, mcpconformance.RunTasksCapabilityNegotiation(ctx, *endpoint, nil)...)
		checks = append(checks, mcpconformance.RunTasksWireFields(ctx, *endpoint, nil)...)
		checks = append(checks, mcpconformance.RunTasksRequestStateRemoval(ctx, *endpoint, nil)...)
		checks = append(checks, mcpconformance.RunTasksRequiredTaskError(ctx, *endpoint, nil)...)
		checks = append(checks, mcpconformance.RunTasksRequestHeaders(ctx, *endpoint, nil)...)
		checks = append(checks, mcpconformance.RunTasksLifecycle(ctx, *endpoint, nil)...)
		checks = append(checks, mcpconformance.RunTasksStatusNotifications()...)
		checks = append(checks, mcpconformance.RunTasksMRTRComposition(ctx, *endpoint, nil)...)
		checks = append(checks, mcpconformance.RunTasksDispatch(ctx, *endpoint, nil)...)
		checks = append(checks, mcpconformance.RunTasksMRTRInput(ctx, *endpoint, nil)...)
		checks = append(checks, mcpconformance.RunJSONSchema2020(ctx, *endpoint, version, nil)...)
		checks = append(checks, mcpconformance.RunHTTPHeaderValidation(ctx, *endpoint, nil)...)
		checks = append(checks, mcpconformance.RunHTTPCustomHeaderValidation(ctx, *endpoint, nil)...)
		checks = append(checks, mcpconformance.RunSkillsDirectory(ctx, *endpoint, nil)...)
		checks = append(checks, mcpconformance.RunSkillsManifest(ctx, *endpoint, nil)...)
		checks = append(checks, mcpconformance.RunSkillsEnumeration(ctx, *endpoint, nil)...)
	}
	result := report{ProtocolVersion: version, Checks: checks}
	if coverage, known := mcpconformance.ServerCoverage(version); known {
		result.Coverage = &coverage
	}
	if coverage, known := mcpconformance.ClientCoverage(version); known {
		result.ClientCoverage = &coverage
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		fmt.Fprintf(errOut, "write report: %v\n", err)
		return 2
	}
	for _, check := range checks {
		if check.Status == "FAILURE" {
			return 1
		}
	}
	return 0
}
