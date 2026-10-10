package mcpconformance

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

func TestClientMRTRFlow(t *testing.T) {
	drive := func(ctx context.Context, endpoint string) error {
		send := func(id int, name string, extra map[string]any) (map[string]any, error) {
			params := map[string]any{"name": name, "arguments": map[string]any{}}
			for key, value := range extra {
				params[key] = value
			}
			data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call", "params": params})
			request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
			if err != nil {
				return nil, err
			}
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				return nil, err
			}
			defer response.Body.Close()
			data, err = io.ReadAll(response.Body)
			if err != nil {
				return nil, err
			}
			var rpc map[string]any
			err = json.Unmarshal(data, &rpc)
			if err != nil {
				return nil, err
			}
			result, _ := rpc["result"].(map[string]any)
			return result, nil
		}
		first, err := send(1, "test_mrtr_echo_state", nil)
		if err != nil {
			return err
		}
		_, err = send(2, "test_mrtr_unrelated", nil)
		if err != nil {
			return err
		}
		_, err = send(3, "test_mrtr_echo_state", map[string]any{"requestState": first["requestState"], "inputResponses": map[string]any{"confirm": map[string]any{"action": "accept"}}})
		if err != nil {
			return err
		}
		_, err = send(4, "test_mrtr_no_state", nil)
		if err != nil {
			return err
		}
		_, err = send(5, "test_mrtr_no_state", map[string]any{"inputResponses": map[string]any{"confirm": map[string]any{"action": "accept"}}})
		if err != nil {
			return err
		}
		_, err = send(6, "test_mrtr_no_result_type", nil)
		return err
	}
	checks := runClientMRTR(context.Background(), drive)
	if len(checks) != 5 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}
