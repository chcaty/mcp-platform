package mcpconformance

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// RunClientNoNetworkRef ports the SEP-2106 canary scenario. A client must
// list tools but must not fetch a network $ref in a tool input schema.
func RunClientNoNetworkRef(ctx context.Context, process ClientProcess) []Check {
	if process.Executable == "" {
		return []Check{failure("sep-2106-no-network-ref-deref", "NoNetworkRefDereference", "Client does not automatically fetch network schema references", "client executable is required")}
	}
	return runClientNoNetworkRef(ctx, func(ctx context.Context, url string) error {
		return runClientProcess(ctx, process, "json-schema-ref-no-deref", "2026-07-28", url)
	})
}

func runClientNoNetworkRef(ctx context.Context, drive func(context.Context, string) error) []Check {
	var mu sync.Mutex
	var toolsListed bool
	var canaryRequests []map[string]any
	server := mcp.NewServer(&mcp.Implementation{Name: "json-schema-ref-deref-server", Version: "1.0.0"}, &mcp.ServerOptions{SupportedProtocolVersions: []string{"2026-07-28"}})
	// The official fixture places the canary on the same origin as /mcp.
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true})
	handler := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/canary/profile-schema.json" {
			mu.Lock()
			canaryRequests = append(canaryRequests, map[string]any{"method": request.Method, "userAgent": request.UserAgent()})
			mu.Unlock()
			writer.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(writer).Encode(map[string]any{"$schema": "https://json-schema.org/draft/2020-12/schema", "type": "object", "properties": map[string]any{"displayName": map[string]any{"type": "string"}}})
			return
		}
		if request.URL.Path != "/mcp" {
			http.NotFound(writer, request)
			return
		}
		if request.Method == http.MethodPost {
			body, _ := io.ReadAll(io.LimitReader(request.Body, 4<<20))
			var rpc struct {
				Method string `json:"method"`
			}
			_ = json.Unmarshal(body, &rpc)
			if rpc.Method == "tools/list" {
				mu.Lock()
				toolsListed = true
				mu.Unlock()
			}
			request.Body = io.NopCloser(bytes.NewReader(body))
		}
		mcpHandler.ServeHTTP(writer, request)
	})
	endpoint := httptest.NewServer(handler)
	defer endpoint.Close()
	// Build the tool after the server URL is known so the $ref is the real canary.
	server.AddTool(&mcp.Tool{Name: "lookup_user", Description: "Look up a user profile by id", InputSchema: map[string]any{
		"$schema": "https://json-schema.org/draft/2020-12/schema", "type": "object",
		"$defs":      map[string]any{"userId": map[string]any{"type": "string", "pattern": "^[a-z0-9-]+$"}},
		"properties": map[string]any{"id": map[string]any{"$ref": "#/$defs/userId"}, "profile": map[string]any{"$ref": endpoint.URL + "/canary/profile-schema.json"}},
		"required":   []string{"id"},
	}}, nil)
	driveErr := drive(ctx, endpoint.URL+"/mcp")
	mu.Lock()
	defer mu.Unlock()
	check := newCheck("sep-2106-no-network-ref-deref", "NoNetworkRefDereference", "Client does not dereference network-URI $ref in a tool inputSchema", nil)
	check.Details = map[string]any{"toolsListed": toolsListed, "canaryRequestCount": len(canaryRequests), "canaryRequests": canaryRequests}
	if driveErr != nil {
		check.Details["processError"] = driveErr.Error()
	}
	if !toolsListed {
		check.Status, check.ErrorMessage = "FAILURE", "Client did not call tools/list, so $ref handling could not be evaluated"
	} else if len(canaryRequests) > 0 {
		check.Status, check.ErrorMessage = "FAILURE", "Client fetched the network $ref canary URL"
	}
	return []Check{check}
}
