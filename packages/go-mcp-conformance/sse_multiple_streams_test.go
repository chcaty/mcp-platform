package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSSEMultipleStreamsAllowsConcurrentJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Mcp-Method") != "tools/list" {
			t.Errorf("method header = %q", request.Header.Get("Mcp-Method"))
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": 1000, "result": map[string]any{"tools": []any{}}})
	}))
	defer server.Close()
	checks := RunSSEMultipleStreams(context.Background(), server.URL, "2026-07-28", server.Client())
	if len(checks) != 2 || checks[0].Status != "SUCCESS" || checks[1].Status != "INFO" {
		t.Fatalf("checks = %+v", checks)
	}
}

func TestSSEMultipleStreamsReadsSSE(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = writer.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1000,\"result\":{\"tools\":[]}}\n\n"))
	}))
	defer server.Close()
	checks := RunSSEMultipleStreams(context.Background(), server.URL, "2026-07-28", server.Client())
	if len(checks) != 2 || checks[0].Status != "SUCCESS" || checks[1].Status != "SUCCESS" {
		t.Fatalf("checks = %+v", checks)
	}
}

func TestSSEMultipleStreamsLegacyNeedsSessionID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-11-25","capabilities":{},"serverInfo":{"name":"test","version":"1"}}}`))
	}))
	defer server.Close()
	checks := RunSSEMultipleStreams(context.Background(), server.URL, "2025-11-25", server.Client())
	if len(checks) != 1 || checks[0].Status != "WARNING" {
		t.Fatalf("checks = %+v", checks)
	}
}
