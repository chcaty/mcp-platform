package mcpconformance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const nonexistentResourceURI = "test://nonexistent-resource-for-conformance-testing"

// RunNotFound ports the 2026-07-28 SEP-2164 resource error scenario.
func RunNotFound(ctx context.Context, session *mcp.ClientSession) []Check {
	if session == nil {
		return []Check{failure("connection", "Connection", "MCP session is required", "nil client session")}
	}
	result, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: nonexistentResourceURI})
	var rpcError *jsonrpc.Error
	_ = errors.As(err, &rpcError)
	noEmpty := newCheck("sep-2164-no-empty-contents", "ResourcesNotFoundNoEmptyContents",
		"Server does not return an empty contents array for a non-existent resource", nil)
	noEmpty.Details = map[string]any{"requestedUri": nonexistentResourceURI, "receivedResult": result != nil}
	if result != nil {
		noEmpty.Details["contentsLength"] = len(result.Contents)
		if len(result.Contents) == 0 {
			noEmpty.Status = "FAILURE"
			noEmpty.ErrorMessage = "Server returned a result with an empty contents array. Servers MUST NOT return an empty contents array for non-existent resources."
		}
	}
	code := newCheck("sep-2164-error-code", "ResourcesNotFoundErrorCode",
		"Server returns -32602 (Invalid Params) for non-existent resource (SHOULD)", nil)
	code.Details = map[string]any{"requestedUri": nonexistentResourceURI, "receivedResult": result != nil}
	if rpcError != nil {
		code.Details["receivedErrorCode"] = rpcError.Code
	}
	if result != nil {
		code.Status = "WARNING"
		code.ErrorMessage = fmt.Sprintf("Server returned a result instead of an error (contents length: %d). Servers SHOULD return a JSON-RPC error for non-existent resources.", len(result.Contents))
	} else if rpcError == nil {
		code.Status = "WARNING"
		code.ErrorMessage = fmt.Sprintf("Expected a JSON-RPC error, got: %v", err)
	} else if rpcError.Code != jsonrpc.CodeInvalidParams {
		code.Status = "WARNING"
		code.ErrorMessage = fmt.Sprintf("Expected error code -32602 (Invalid Params), got %d.", rpcError.Code)
		if rpcError.Code == -32002 {
			code.ErrorMessage += " Code -32002 was used in earlier spec versions but SEP-2164 standardizes on -32602."
		}
	}
	data := newCheck("sep-2164-data-uri", "ResourcesNotFoundDataUri",
		"Server includes the requested URI in the error data field (SHOULD)", nil)
	data.Details = map[string]any{"requestedUri": nonexistentResourceURI}
	if rpcError == nil {
		data.Status = "FAILURE"
		data.ErrorMessage = "No JSON-RPC error received; cannot evaluate data field."
	} else {
		var errorData struct {
			URI string `json:"uri"`
		}
		_ = json.Unmarshal(rpcError.Data, &errorData)
		data.Details["receivedDataUri"] = errorData.URI
		if errorData.URI != nonexistentResourceURI {
			data.Status = "WARNING"
			data.ErrorMessage = fmt.Sprintf("Error data.uri is %q, expected %q. This is a SHOULD requirement.", errorData.URI, nonexistentResourceURI)
		}
	}
	return []Check{noEmpty, code, data}
}
