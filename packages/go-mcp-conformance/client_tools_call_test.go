package mcpconformance

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestClientToolsCallFixtureBothProtocols(t *testing.T) {
	for _, version := range []string{"2025-11-25", "2026-07-28"} {
		t.Run(version, func(t *testing.T) {
			drive := func(ctx context.Context, endpoint string) error {
				client := mcp.NewClient(&mcp.Implementation{Name: "fixture-client", Version: "1"}, nil)
				session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, DisableStandaloneSSE: true}, &mcp.ClientSessionOptions{ProtocolVersion: version})
				if err != nil {
					return err
				}
				defer session.Close()
				_, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "add_numbers", Arguments: map[string]any{"a": 2, "b": 3}})
				return err
			}
			checks := runClientToolsCall(context.Background(), version, drive)
			if len(checks) != 1 || checks[0].Status != "SUCCESS" {
				t.Fatalf("checks = %+v", checks)
			}
		})
	}
}
