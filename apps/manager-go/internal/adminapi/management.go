package adminapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/mcp-platform/manager/internal/authorization"
	"github.com/mcp-platform/manager/internal/managementmcp"
)

// Execute implements managementmcp.Executor. The only available operations are
// fixed here; model input can never select an HTTP method, URL or secret binding.
// Console HTTP requests do not use this adapter or its model credential scope.
func (api *API) Execute(ctx context.Context, toolName string, raw json.RawMessage, grant *authorization.Grant) (any, error) {
	if !grant.ActiveAt(time.Now()) {
		return nil, errors.New("a valid management authorization code is required")
	}
	tool, ok := managementmcp.LookupTool(toolName)
	if !ok {
		return nil, errors.New("unknown management tool")
	}
	if tool.Permission != "" && !grant.AllowsPermission(tool.Permission) {
		return nil, fmt.Errorf("authorization code does not permit %s", tool.Permission)
	}
	args, err := decodeManagementArguments(raw, tool)
	if err != nil {
		return nil, err
	}
	if api == nil || api.plane == nil {
		return nil, errors.New("management control plane is unavailable")
	}
	ctx = withManagementGrant(ctx, grant)
	request, err := args.request(ctx, toolName)
	if err != nil {
		return nil, err
	}
	writer := &managementResponse{header: make(http.Header)}
	// Authenticate was already performed by managementmcp for this exact call.
	// Reuse validation and runtime recovery checks without Console admission.
	api.apiRecover(api.apiRecoveryGuard(api.route)).ServeHTTP(writer, request)
	var result any
	decoder := json.NewDecoder(&writer.body)
	decoder.UseNumber() // Log byte cursors can exceed the exact range of a float64.
	if err := decoder.Decode(&result); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return nil, errors.New("management operation returned an invalid response")
	}
	if writer.status >= http.StatusBadRequest {
		if object, ok := result.(map[string]any); ok {
			if message, ok := object["error"].(string); ok {
				return nil, errors.New(message)
			}
		}
		return nil, fmt.Errorf("management operation failed with status %d", writer.status)
	}
	return projectManagementResult(toolName, result)
}

type managementResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (w *managementResponse) Header() http.Header { return w.header }

func (w *managementResponse) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *managementResponse) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.body.Write(data)
}
