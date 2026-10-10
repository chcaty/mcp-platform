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

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("mcp-conformance-auth-server-go", flag.ContinueOnError)
	flags.SetOutput(errOut)
	issuer := flags.String("url", "", "authorization server issuer URL")
	scenario := flags.String("scenario", "all", "authorization-server-metadata-endpoint, authorization-code-grant, dpop, or all")
	clientID := flags.String("client-id", "", "registered OAuth client ID")
	clientSecret := flags.String("client-secret", "", "registered OAuth client secret")
	resource := flags.String("resource", "", "RFC 8707 resource URI")
	port := flags.Int("port", 3001, "registered localhost callback port")
	timeout := flags.Duration("timeout", 5*time.Minute, "authorization callback deadline")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *issuer == "" || (*scenario != "all" && *scenario != "metadata" && *scenario != "authorization-server-metadata-endpoint" && *scenario != "authorization-code-grant" && *scenario != "dpop") || *port < 0 || *port > 65535 {
		fmt.Fprintln(errOut, "provide -url, a supported -scenario, and a valid -port")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	options := mcpconformance.AuthorizationServerOptions{Issuer: *issuer, ClientID: *clientID, ClientSecret: *clientSecret, Resource: *resource, Port: *port, OnAuthorizationURL: func(raw string) { fmt.Fprintf(errOut, "Open this URL to authorize the registered client:\n%s\n", raw) }}
	checks := []mcpconformance.Check{}
	if *scenario == "all" || *scenario == "metadata" || *scenario == "authorization-server-metadata-endpoint" {
		checks = append(checks, mcpconformance.RunAuthorizationServerMetadata(ctx, *issuer, nil)...)
	}
	if *scenario == "all" || *scenario == "authorization-code-grant" {
		checks = append(checks, mcpconformance.RunAuthorizationCodeGrant(ctx, options, nil)...)
	}
	if *scenario == "all" || *scenario == "dpop" {
		checks = append(checks, mcpconformance.RunAuthorizationServerDPoP(ctx, options, nil)...)
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(map[string]any{"checks": checks, "issuer": *issuer}); err != nil {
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
