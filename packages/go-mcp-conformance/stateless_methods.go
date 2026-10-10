package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// RunStatelessRemovedMethods ports the removed-method and unknown-method
// portion of server-stateless. It also checks JSON-RPC ID echo on the error
// responses produced by these probes.
func RunStatelessRemovedMethods(ctx context.Context, endpoint, version string, client *http.Client) []Check {
	checks := make([]Check, 0, 7)
	meta := map[string]any{
		"io.modelcontextprotocol/protocolVersion":    version,
		"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "conformance-client", "version": "1.0.0"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}
	methods := []string{"initialize", "ping", "logging/setLevel", "resources/subscribe", "resources/unsubscribe", "unknown/method"}
	errorCount := 0
	idMismatch := ""
	for _, method := range methods {
		id := 500
		checkID := "sep-2575-http-server-method-not-found-404-" + strings.ToLower(strings.ReplaceAll(method, "/", "-"))
		name := "HttpServerMethodNotFound404" + strings.ReplaceAll(method, "/", "")
		if method == "unknown/method" {
			id = 601
			checkID = "sep-2575-http-server-method-not-found-404"
			name = "HttpServerMethodNotFound404"
		}
		response, err := sendRawRPC(ctx, client, endpoint, version, method, map[string]any{"_meta": meta}, id)
		check := newCheck(checkID, name, fmt.Sprintf("Removed or unknown method %q returns HTTP 404 and JSON-RPC -32601", method), nil)
		check.Details = map[string]any{"response": response.Body}
		if err != nil {
			check.Status, check.ErrorMessage = "FAILURE", "Method probe failed: "+err.Error()
		} else {
			if response.Status != http.StatusNotFound || rpcErrorCode(response.Body) != -32601 {
				check.Status, check.ErrorMessage = "FAILURE", fmt.Sprintf("Expected HTTP 404 and -32601, got HTTP %d and %d", response.Status, rpcErrorCode(response.Body))
			}
			if response.Body["error"] != nil {
				errorCount++
				if response.Body["id"] != float64(id) && idMismatch == "" {
					idMismatch = fmt.Sprintf("Expected error response id %d, got %v", id, response.Body["id"])
				}
			}
		}
		checks = append(checks, check)
	}
	idCheck := newCheck("sep-2575-http-server-error-jsonrpc-id", "HttpServerErrorJsonrpcId", "All error responses carry the request JSON-RPC id", nil)
	idCheck.Details = map[string]any{"errorResponsesObserved": errorCount}
	if idMismatch != "" {
		idCheck.Status, idCheck.ErrorMessage = "FAILURE", idMismatch
	} else if errorCount == 0 {
		idCheck.Status, idCheck.ErrorMessage = "FAILURE", "No error responses were observed, so ID echo could not be validated"
		idCheck.Details["untestable"] = true
	}
	return append(checks, idCheck)
}
