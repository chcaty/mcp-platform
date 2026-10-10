package mcpconformance

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestClientInvalidToolHeadersKeepsValidTool(t *testing.T) {
	drive := func(ctx context.Context, endpoint string) error {
		for index, item := range []struct {
			method string
			params map[string]any
		}{
			{"tools/list", map[string]any{}},
			{"tools/call", map[string]any{"name": "valid_tool", "arguments": map[string]any{"region": "us"}}},
		} {
			body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": index + 1, "method": item.method, "params": item.params})
			request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
			if err != nil {
				return err
			}
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				return err
			}
			_ = response.Body.Close()
		}
		return nil
	}
	checks := runClientInvalidToolHeaders(context.Background(), drive)
	if len(checks) != 12 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}

func TestClientInvalidToolHeadersWithOfficialGoSDK(t *testing.T) {
	checks := runClientInvalidToolHeaders(context.Background(), func(ctx context.Context, endpoint string) error {
		client := mcp.NewClient(&mcp.Implementation{Name: "official-go-sdk-client", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, DisableStandaloneSSE: true}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
		if err != nil {
			return err
		}
		defer session.Close()
		listed, err := session.ListTools(ctx, nil)
		if err != nil {
			return err
		}
		for _, tool := range listed.Tools {
			if tool.Name != "valid_tool" {
				t.Errorf("invalid tool survived official Go SDK filter: %s", tool.Name)
			}
		}
		_, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "valid_tool", Arguments: map[string]any{"region": "us"}})
		return err
	})
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("official Go SDK check = %+v", check)
		}
	}
}
