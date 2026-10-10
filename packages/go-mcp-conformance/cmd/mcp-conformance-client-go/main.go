package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/mcp-platform/mcpconformance"
)

type arguments []string

func (a *arguments) String() string         { return fmt.Sprint([]string(*a)) }
func (a *arguments) Set(value string) error { *a = append(*a, value); return nil }

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("mcp-conformance-client-go", flag.ContinueOnError)
	flags.SetOutput(errOut)
	command := flags.String("command", "", "client executable; fixture URL is appended")
	version := flags.String("protocol-version", "2026-07-28", "MCP protocol version")
	scenario := flags.String("scenario", "tools_call", "official client scenario")
	requirements := flags.String("requirements", "", "run every required client scenario for a frozen revision")
	extensions := flags.Bool("extensions", false, "include implemented unscored client extension scenarios in -requirements batch")
	timeout := flags.Duration("timeout", 30*time.Second, "client process timeout")
	var commandArgs arguments
	flags.Var(&commandArgs, "arg", "client command argument (repeatable)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *command == "" {
		fmt.Fprintln(errOut, "-command is required")
		return 2
	}
	process := mcpconformance.ClientProcess{Executable: *command, Arguments: commandArgs}
	if *requirements != "" {
		coverage, known := mcpconformance.ClientCoverage(*requirements)
		if !known {
			fmt.Fprintf(errOut, "unknown frozen requirements revision %q\n", *requirements)
			return 2
		}
		if !coverage.Complete {
			fmt.Fprintf(errOut, "Go client runner has %d unported required scenarios\n", len(coverage.Missing))
			return 2
		}
		type scenarioResult struct {
			Scenario string                 `json:"scenario"`
			Checks   []mcpconformance.Check `json:"checks"`
		}
		result := struct {
			ProtocolVersion string                  `json:"protocolVersion"`
			Requirements    string                  `json:"requirements"`
			Results         []scenarioResult        `json:"results"`
			Coverage        mcpconformance.Coverage `json:"coverage"`
		}{ProtocolVersion: *requirements, Requirements: *requirements, Results: []scenarioResult{}, Coverage: coverage}
		failed := false
		selected := append([]string{}, coverage.Required...)
		if *extensions {
			for _, item := range coverage.NotScored {
				if item.Implemented {
					selected = append(selected, item.Scenario)
				}
			}
			if *requirements == "2026-07-28" {
				selected = append(selected,
					"sep-2640-client-no-prefetch",
					"sep-2640-client-verify-digest",
					"sep-2640-client-verify-size",
					"sep-2640-client-verify-frontmatter")
			}
		}
		for _, name := range selected {
			ctx, cancel := context.WithTimeout(context.Background(), *timeout)
			checks := executeScenario(ctx, process, *requirements, name)
			cancel()
			result.Results = append(result.Results, scenarioResult{Scenario: name, Checks: checks})
			for _, check := range checks {
				if check.Status == "FAILURE" {
					failed = true
				}
			}
		}
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(result); err != nil {
			fmt.Fprintln(errOut, err)
			return 2
		}
		if failed {
			return 1
		}
		return 0
	}
	if !mcpconformance.HasClientScenario(*scenario) {
		fmt.Fprintf(errOut, "scenario %q has not been ported to Go\n", *scenario)
		return 2
	}
	if !mcpconformance.ScenarioApplicable("client", *scenario, *version) {
		fmt.Fprintf(errOut, "scenario %q does not apply to protocol %s\n", *scenario, *version)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	checks := executeScenario(ctx, process, *version, *scenario)
	result := struct {
		ProtocolVersion string                   `json:"protocolVersion"`
		Scenario        string                   `json:"scenario"`
		Checks          []mcpconformance.Check   `json:"checks"`
		Coverage        *mcpconformance.Coverage `json:"coverage,omitempty"`
	}{ProtocolVersion: *version, Scenario: *scenario, Checks: checks}
	if coverage, known := mcpconformance.ClientCoverage(*version); known {
		result.Coverage = &coverage
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	for _, check := range checks {
		if check.Status == "FAILURE" {
			return 1
		}
	}
	return 0
}

func executeScenario(ctx context.Context, process mcpconformance.ClientProcess, version, scenario string) []mcpconformance.Check {
	return mcpconformance.RunClientScenario(ctx, process, version, scenario)
}
