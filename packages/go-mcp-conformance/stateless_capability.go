package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
)

// RunStatelessCapability ports the two SEP-2575 checks that require the
// official test_missing_capability diagnostic tool on a dedicated fixture.
func RunStatelessCapability(ctx context.Context, endpoint, version string, client *http.Client) []Check {
	listed, listErr := sendStatelessRPC(ctx, client, endpoint, version, "tools/list", nil, 202)
	toolListed := false
	if tools, ok := objectField(listed.Body, "result")["tools"].([]any); ok {
		for _, item := range tools {
			if object, ok := item.(map[string]any); ok && object["name"] == "test_missing_capability" {
				toolListed = true
			}
		}
	}
	response, callErr := sendStatelessRPC(ctx, client, endpoint, version, "tools/call", map[string]any{"name": "test_missing_capability", "arguments": map[string]any{}}, 401)
	code := rpcErrorCode(response.Body)
	capability := newCheck("sep-2575-server-rejects-undeclared-capability", "ServerRejectsUndeclaredCapability", "Server rejects a call that needs undeclared client sampling capability with -32021", nil)
	capability.Details = map[string]any{"response": response.Body, "toolListed": toolListed}
	status := newCheck("sep-2575-missing-capability-http-400", "MissingCapabilityHttp400", "MissingRequiredClientCapabilityError returns HTTP 400", nil)
	status.Details = map[string]any{"response": response.Body, "httpStatus": response.Status}
	if listErr != nil || callErr != nil {
		reason := fmt.Sprintf("Diagnostic probe failed: list=%v call=%v", listErr, callErr)
		capability.Status, capability.ErrorMessage = "FAILURE", reason
		status.Status, status.ErrorMessage = "FAILURE", reason
		return []Check{capability, status}
	}
	if code != -32021 {
		capability.Status = "FAILURE"
		switch {
		case response.Body["result"] != nil:
			capability.ErrorMessage = "Server executed test_missing_capability without declared sampling capability"
		case toolListed:
			capability.ErrorMessage = fmt.Sprintf("Expected -32021, got %d", code)
		default:
			capability.ErrorMessage = "Diagnostic tool test_missing_capability is not listed, so this requirement could not be exercised"
			capability.Details["untestable"] = true
		}
		status.Status, status.ErrorMessage = "FAILURE", "MissingRequiredClientCapabilityError was not returned, so its HTTP status could not be validated"
		status.Details["untestable"] = true
		return []Check{capability, status}
	}
	required := objectField(objectField(response.Body, "error"), "data")["requiredCapabilities"]
	requiredObject, ok := required.(map[string]any)
	if !ok {
		capability.Status, capability.ErrorMessage = "FAILURE", "error.data.requiredCapabilities must be a ClientCapabilities object"
	} else if _, ok := requiredObject["sampling"].(map[string]any); !ok {
		capability.Status, capability.ErrorMessage = "FAILURE", "error.data.requiredCapabilities must contain sampling as an object"
	}
	if response.Status != http.StatusBadRequest {
		status.Status, status.ErrorMessage = "FAILURE", fmt.Sprintf("Expected HTTP 400, got %d", response.Status)
	}
	return []Check{capability, status}
}
