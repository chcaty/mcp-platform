package mcpconformance

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestClientJSONSchema2020Preservation(t *testing.T) {
	checks := runClientJSONSchema2020(context.Background(), "2026-07-28", func(ctx context.Context, endpoint string) error {
		call := func(method string, params map[string]any, id int) (map[string]any, error) {
			payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
			request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
			if err != nil {
				return nil, err
			}
			request.Header.Set("Content-Type", "application/json")
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				return nil, err
			}
			defer response.Body.Close()
			var body map[string]any
			err = json.NewDecoder(response.Body).Decode(&body)
			return objectField(body, "result"), err
		}
		listed, err := call("tools/list", map[string]any{}, 1)
		if err != nil {
			return err
		}
		tools, _ := listed["tools"].([]any)
		for _, item := range tools {
			tool, _ := item.(map[string]any)
			if tool["name"] == "json_schema_2020_12_tool" {
				_, err = call("tools/call", map[string]any{"name": "json_schema_echo", "arguments": map[string]any{"schema": tool["inputSchema"]}}, 2)
				return err
			}
		}
		return nil
	})
	if len(checks) != 8 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}
