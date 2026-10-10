package mcpconformance

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestClientNoNetworkRefCanary(t *testing.T) {
	drive := func(ctx context.Context, endpoint string) error {
		client := mcp.NewClient(&mcp.Implementation{Name: "fixture-client", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, DisableStandaloneSSE: true}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
		if err != nil {
			return err
		}
		defer session.Close()
		_, err = session.ListTools(ctx, nil)
		return err
	}
	checks := runClientNoNetworkRef(context.Background(), drive)
	if len(checks) != 1 || checks[0].Status != "SUCCESS" {
		t.Fatalf("checks = %+v", checks)
	}
	badDrive := func(ctx context.Context, endpoint string) error {
		if err := drive(ctx, endpoint); err != nil {
			return err
		}
		response, err := http.Get(strings.TrimSuffix(endpoint, "/mcp") + "/canary/profile-schema.json")
		if err != nil {
			return err
		}
		return response.Body.Close()
	}
	checks = runClientNoNetworkRef(context.Background(), badDrive)
	if len(checks) != 1 || checks[0].Status != "FAILURE" {
		t.Fatalf("bad checks = %+v", checks)
	}
}
