package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServerHeaderValidation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		defer request.Body.Close()
		var rpc struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		result := map[string]any{"resultType": "complete"}
		status := http.StatusOK
		mismatch := strings.TrimSpace(request.Header.Get("Mcp-Method")) != rpc.Method
		if rpc.Method == "tools/list" {
			result["tools"] = []map[string]any{{"name": "echo", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"message": map[string]any{"type": "string", "x-mcp-header": "Message"}}, "required": []string{"message"}}}}
		} else if rpc.Method == "tools/call" {
			name, _ := rpc.Params["name"].(string)
			if strings.TrimSpace(request.Header.Get("Mcp-Name")) != name {
				mismatch = true
			}
			if message, ok := objectField(rpc.Params, "arguments")["message"].(string); ok {
				header := request.Header.Get("Mcp-Param-Message")
				if strings.HasPrefix(header, "=?base64?") && strings.HasSuffix(header, "?=") {
					if header == "=?base64?SGVsbG8=?=" {
						header = "Hello"
					} else {
						mismatch = true
					}
				}
				if header != message {
					mismatch = true
				}
			}
			result["content"] = []map[string]string{{"type": "text", "text": "ok"}}
		}
		response := map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result}
		if mismatch {
			status = http.StatusBadRequest
			delete(response, "result")
			response["error"] = map[string]any{"code": -32020, "message": "header mismatch"}
		}
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(status)
		_ = json.NewEncoder(writer).Encode(response)
	}))
	defer server.Close()
	for _, group := range [][]Check{RunHTTPHeaderValidation(context.Background(), server.URL, nil), RunHTTPCustomHeaderValidation(context.Background(), server.URL, nil)} {
		if len(group) == 0 {
			t.Fatal("no checks")
		}
		for _, check := range group {
			if check.Status != "SUCCESS" {
				t.Errorf("check = %+v", check)
			}
		}
	}
}
