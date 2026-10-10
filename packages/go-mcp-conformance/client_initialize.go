package mcpconformance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
)

// RunClientInitialize ports the official 2025-11-25 client initialize
// scenario. The fixture answers initialize and tools/list and records the
// client's handshake fields.
func RunClientInitialize(ctx context.Context, version string, process ClientProcess) []Check {
	if process.Executable == "" {
		return []Check{failure("mcp-client-initialization", "MCPClientInitialization", "Validates that MCP client properly initializes with server", "client executable is required")}
	}
	return runClientInitialize(ctx, version, func(ctx context.Context, url string) error {
		return runClientProcess(ctx, process, "initialize", version, url)
	})
}

func runClientInitialize(ctx context.Context, version string, drive func(context.Context, string) error) []Check {
	var mu sync.Mutex
	var params map[string]any
	handler := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		defer request.Body.Close()
		var rpc struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := json.NewDecoder(request.Body).Decode(&rpc); err != nil {
			http.Error(writer, "parse error", http.StatusBadRequest)
			return
		}
		if rpc.Method == "notifications/initialized" {
			writer.WriteHeader(http.StatusAccepted)
			return
		}
		result := map[string]any{}
		switch rpc.Method {
		case "initialize":
			mu.Lock()
			params = rpc.Params
			mu.Unlock()
			responseVersion, _ := rpc.Params["protocolVersion"].(string)
			if !slices.Contains([]string{"2025-06-18", "2025-11-25", "2026-07-28"}, responseVersion) {
				responseVersion = "2025-11-25"
			}
			result = map[string]any{"protocolVersion": responseVersion, "serverInfo": map[string]string{"name": "test-server", "version": "1.0.0"}, "capabilities": map[string]any{}}
		case "tools/list":
			result = map[string]any{"tools": []any{}}
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	driveErr := drive(ctx, server.URL)
	mu.Lock()
	defer mu.Unlock()
	check := newCheck("mcp-client-initialization", "MCPClientInitialization", "Validates that MCP client properly initializes with server", nil)
	info := objectField(params, "clientInfo")
	sentVersion, _ := params["protocolVersion"].(string)
	valid := slices.Contains([]string{"2025-06-18", "2025-11-25", "2026-07-28"}, sentVersion)
	check.Details = map[string]any{"protocolVersionSent": sentVersion, "expectedSpecVersion": version, "versionMatch": valid, "clientName": info["name"], "clientVersion": info["version"]}
	var errors []string
	if sentVersion == "" {
		errors = append(errors, "Protocol version not provided")
	}
	if !valid {
		errors = append(errors, fmt.Sprintf("Version mismatch: expected %s, got %s", version, sentVersion))
	}
	if info["name"] == nil || info["name"] == "" {
		errors = append(errors, "Client name missing")
	}
	if info["version"] == nil || info["version"] == "" {
		errors = append(errors, "Client version missing")
	}
	if driveErr != nil {
		check.Details["processError"] = driveErr.Error()
	}
	if len(errors) > 0 {
		check.Status, check.ErrorMessage = "FAILURE", joinErrors(errors)
	}
	if params == nil && driveErr != nil {
		check.Status, check.ErrorMessage = "FAILURE", "Client did not initialize: "+driveErr.Error()
	}
	if params == nil {
		return []Check{check}
	}
	serverInfo := newCheck("server-info", "ServerInfo", "Test server info returned to client", nil)
	serverInfo.Status = "INFO"
	serverInfo.Details = map[string]any{"serverName": "test-server", "serverVersion": "1.0.0"}
	return []Check{check, serverInfo}
}

func joinErrors(values []string) string {
	result := ""
	for _, value := range values {
		if result != "" {
			result += "; "
		}
		result += value
	}
	return result
}
