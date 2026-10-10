package mcpconformance

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestClientCustomHeadersOfficialFixture(t *testing.T) {
	drive := func(ctx context.Context, endpoint string) error {
		for index, item := range []struct {
			name string
			args map[string]any
		}{
			{"test_custom_headers", customHeaderArguments},
			{"test_custom_headers_null", map[string]any{"region": "us-east1", "priority": 1, "verbose": nil, "query": "SELECT 1"}},
		} {
			body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": index + 1, "method": "tools/call", "params": map[string]any{"name": item.name, "arguments": item.args}})
			request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
			if err != nil {
				return err
			}
			if index == 0 {
				for _, field := range customHeaderCases {
					value, present := item.args[field.property]
					if !present || value == nil {
						continue
					}
					encoded := ""
					switch value := value.(type) {
					case string:
						encoded = value
					case bool:
						encoded = strconv.FormatBool(value)
					case int:
						encoded = strconv.Itoa(value)
					}
					if needsCustomHeaderBase64(encoded) {
						encoded = "=?base64?" + base64.StdEncoding.EncodeToString([]byte(encoded)) + "?="
					}
					request.Header.Set("Mcp-Param-"+field.header, encoded)
				}
			} else {
				request.Header.Set("Mcp-Param-Region", "us-east1")
				request.Header.Set("Mcp-Param-Priority", "1")
			}
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				return err
			}
			_ = response.Body.Close()
		}
		return nil
	}
	checks := runClientCustomHeaders(context.Background(), drive)
	if len(checks) != 18 {
		t.Fatalf("check count = %d, checks = %+v", len(checks), checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}

func TestClientCustomHeaderUnsafeEncoding(t *testing.T) {
	header := http.Header{}
	header.Set("Mcp-Param-NonAscii", "Hello, 世界")
	if check := checkCustomParam(header, "NonAscii", "Hello, 世界", "string"); check.Status != "FAILURE" {
		t.Fatalf("unencoded unsafe value = %+v", check)
	}
	if check := checkCustomParam(header, "Region", "us-west1", "string"); check.Status != "FAILURE" {
		t.Fatalf("missing header = %+v", check)
	}
}

func TestClientCustomHeadersWithOfficialGoSDK(t *testing.T) {
	checks := runClientCustomHeaders(context.Background(), func(ctx context.Context, endpoint string) error {
		client := mcp.NewClient(&mcp.Implementation{Name: "official-go-sdk-client", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, DisableStandaloneSSE: true}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
		if err != nil {
			return err
		}
		defer session.Close()
		if _, err := session.ListTools(ctx, nil); err != nil {
			return err
		}
		if _, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "test_custom_headers", Arguments: customHeaderArguments}); err != nil {
			return err
		}
		_, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "test_custom_headers_null", Arguments: map[string]any{"region": "us-east1", "priority": 1, "verbose": nil, "query": "SELECT 1"}})
		return err
	})
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("official Go SDK check = %+v", check)
		}
	}
}
