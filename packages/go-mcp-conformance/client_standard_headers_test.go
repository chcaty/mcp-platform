package mcpconformance

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestClientStandardHeadersTracksObservedAndSkippedMethods(t *testing.T) {
	drive := func(ctx context.Context, endpoint string) error {
		for index, item := range []struct {
			method, name string
			params       map[string]any
		}{
			{"tools/list", "", map[string]any{}},
			{"tools/call", "test_headers", map[string]any{"name": "test_headers", "arguments": map[string]any{}}},
			{"resources/read", "file:///path/to/file%20name.txt", map[string]any{"uri": "file:///path/to/file%20name.txt"}},
			{"prompts/get", "test_prompt", map[string]any{"name": "test_prompt"}},
		} {
			body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": index + 1, "method": item.method, "params": item.params})
			request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
			if err != nil {
				return err
			}
			request.Header.Set("Mcp-Method", item.method)
			if item.name != "" {
				request.Header.Set("Mcp-Name", item.name)
			}
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				return err
			}
			_ = response.Body.Close()
		}
		return nil
	}
	checks := runClientStandardHeaders(context.Background(), drive)
	if len(checks) != 11 {
		t.Fatalf("checks = %+v", checks)
	}
	success, skipped := 0, 0
	for _, check := range checks {
		if check.Status == "SUCCESS" {
			success++
		}
		if check.Status == "SKIPPED" {
			skipped++
		}
		if check.Status == "FAILURE" {
			t.Errorf("check = %+v", check)
		}
	}
	if success != 7 || skipped != 4 {
		t.Fatalf("success=%d skipped=%d checks=%+v", success, skipped, checks)
	}
}
