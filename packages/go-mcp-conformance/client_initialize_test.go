package mcpconformance

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestClientInitializeFixture(t *testing.T) {
	drive := func(ctx context.Context, endpoint string) error {
		client := mcp.NewClient(&mcp.Implementation{Name: "fixture-client", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, DisableStandaloneSSE: true}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
		if err != nil {
			return err
		}
		defer session.Close()
		_, err = session.ListTools(ctx, nil)
		return err
	}
	checks := runClientInitialize(context.Background(), "2025-11-25", drive)
	if len(checks) != 2 || checks[0].Status != "SUCCESS" || checks[1].Status != "INFO" {
		t.Fatalf("checks = %+v", checks)
	}
}
