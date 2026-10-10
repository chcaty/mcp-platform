package mcpconformance

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNotFoundScenarioDistinguishesRequiredAndShouldChecks(t *testing.T) {
	for _, tc := range []struct {
		name        string
		registerURI bool
		want        []string
	}{
		{"proper error", false, []string{"SUCCESS", "SUCCESS", "SUCCESS"}},
		{"empty result", true, []string{"FAILURE", "WARNING", "FAILURE"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			server := mcp.NewServer(&mcp.Implementation{Name: "not-found-fixture", Version: "1"}, nil)
			if tc.registerURI {
				server.AddResource(&mcp.Resource{Name: "bad", URI: nonexistentResourceURI},
					func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
						return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{}}, nil
					})
			}
			clientTransport, serverTransport := mcp.NewInMemoryTransports()
			serverSession, err := server.Connect(ctx, serverTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = serverSession.Close() })
			client := mcp.NewClient(&mcp.Implementation{Name: "conformance", Version: "1"}, nil)
			session, err := client.Connect(ctx, clientTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = session.Close() })
			checks := RunNotFound(ctx, session)
			if len(checks) != len(tc.want) {
				t.Fatalf("checks = %+v", checks)
			}
			for i, check := range checks {
				if check.Status != tc.want[i] || len(check.SpecReferences) == 0 {
					t.Errorf("check %d = %+v; want %s", i, check, tc.want[i])
				}
			}
		})
	}
}
