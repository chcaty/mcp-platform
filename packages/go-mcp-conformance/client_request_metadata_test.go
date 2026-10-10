package mcpconformance

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestClientRequestMetadataChecksAndRetry(t *testing.T) {
	drive := func(ctx context.Context, endpoint string) error {
		for i := 0; i < 2; i++ {
			body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": i + 1, "method": "tools/list", "params": map[string]any{"_meta": map[string]any{
				"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
				"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "fixture", "version": "1"},
				"io.modelcontextprotocol/clientCapabilities": map[string]any{"sampling": map[string]any{}},
			}}})
			request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
			if err != nil {
				return err
			}
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Mcp-Protocol-Version", "2026-07-28")
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				return err
			}
			_ = response.Body.Close()
		}
		return nil
	}
	checks := runClientRequestMetadata(context.Background(), drive)
	if len(checks) != 8 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.ID == "sep-2575-client-declares-roots-capability" || check.ID == "sep-2575-client-declares-elicitation-capability" {
			if check.Status != "SKIPPED" {
				t.Errorf("optional capability check = %+v", check)
			}
		} else if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}
