package adminapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/authorization"
)

var managementEntityID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$`)
var managementImageTag = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)

type managementArguments struct {
	RepoID        string `json:"repoId,omitempty"`
	McpID         string `json:"mcpId,omitempty"`
	Ref           string `json:"ref,omitempty"`
	Tag           string `json:"tag,omitempty"`
	BuildID       string `json:"buildId,omitempty"`
	DeploymentID  string `json:"deploymentId,omitempty"`
	PublicationID string `json:"publicationId,omitempty"`
	Lines         *int   `json:"lines,omitempty"`
	ByteOffset    *int64 `json:"byteOffset,omitempty"`
	LineOffset    *int   `json:"lineOffset,omitempty"`
	Generation    string `json:"generation,omitempty"`
}

type managementOperation struct {
	method, path, permission string
	fields                   []string
}

// Execute implements managementmcp.Executor. The only available operations are
// fixed here; model input can never select an HTTP method, URL or secret binding.
// Console HTTP requests do not use this adapter or its model credential scope.
func (api *API) Execute(ctx context.Context, toolName string, raw json.RawMessage, grant *authorization.Grant) (any, error) {
	if grant == nil || !grant.Enabled || len(grant.MCPIDs) == 0 || grant.ExpiresAt != nil && !grant.ExpiresAt.After(time.Now()) {
		return nil, errors.New("a valid management authorization code is required")
	}
	operation, ok := managementOperations()[toolName]
	if !ok {
		return nil, errors.New("unknown management tool")
	}
	if operation.permission != "" && !grant.AllowsPermission(operation.permission) {
		return nil, fmt.Errorf("authorization code does not permit %s", operation.permission)
	}
	args, err := decodeManagementArguments(raw, operation.fields)
	if err != nil {
		return nil, err
	}
	if api == nil || api.plane == nil {
		return nil, errors.New("management control plane is unavailable")
	}
	ctx = withManagementGrant(ctx, grant)
	var body map[string]any
	switch toolName {
	case "build_mcp", "create_pipeline", "deploy_mcp":
		if !managementEntityID.MatchString(args.RepoID) || !managementEntityID.MatchString(args.McpID) {
			return nil, errors.New("repoId and mcpId must be valid identifiers")
		}
		if !grant.AllowsMCP(args.McpID) {
			return nil, errors.New("MCP is outside this authorization code's scope")
		}
		body = map[string]any{"repoId": args.RepoID, "mcpId": args.McpID}
		if toolName == "deploy_mcp" {
			if !managementImageTag.MatchString(args.Tag) {
				return nil, errors.New("tag must be a valid built image tag")
			}
			body["tag"] = args.Tag
			if args.DeploymentID != "" {
				if !managementEntityID.MatchString(args.DeploymentID) {
					return nil, errors.New("deploymentId must be a valid identifier")
				}
				body["id"] = args.DeploymentID
			}
		} else {
			if !apiFullCommitPattern.MatchString(args.Ref) {
				return nil, errors.New("ref must be a full Git commit hash")
			}
			body["ref"] = args.Ref
		}
	case "read_build_log":
		if !managementEntityID.MatchString(args.BuildID) {
			return nil, errors.New("buildId must be a valid identifier")
		}
		operation.path = "/api/builds/" + args.BuildID + "/log"
	case "read_deployment_log", "retry_deployment", "rollback_deployment":
		if !managementEntityID.MatchString(args.DeploymentID) {
			return nil, errors.New("deploymentId must be a valid identifier")
		}
		suffix := "/log"
		if toolName == "retry_deployment" {
			suffix = "/retry"
		} else if toolName == "rollback_deployment" {
			suffix = "/rollback"
		}
		operation.path = "/api/deployments/" + args.DeploymentID + suffix
	case "publish_tools":
		if !managementEntityID.MatchString(args.PublicationID) {
			return nil, errors.New("publicationId must be a valid identifier")
		}
		publications := api.plane.Publications()
		if publications == nil {
			return nil, errors.New("tool publications are unavailable")
		}
		publication := publications.Get(args.PublicationID)
		if publication == nil {
			return nil, errors.New("unknown tool publication")
		}
		if err := api.authorizeManagementPublication(ctx, grant, *publication); err != nil {
			return nil, err
		}
		operation.path = "/api/tool-publications/" + args.PublicationID + "/publish"
	}
	if toolName == "read_build_log" || toolName == "read_deployment_log" {
		query, err := args.logQuery()
		if err != nil {
			return nil, err
		}
		operation.path += "?" + query.Encode()
	}
	var payload []byte
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			return nil, errors.New("management arguments could not be encoded")
		}
	}
	request, err := http.NewRequestWithContext(ctx, operation.method, operation.path, bytes.NewReader(payload))
	if err != nil {
		return nil, errors.New("management request could not be created")
	}
	request.Header.Set("Content-Type", "application/json")
	writer := &managementResponse{header: make(http.Header)}
	// Authenticate was already performed by managementmcp for this exact call.
	// Reuse validation and runtime recovery checks without Console admission.
	api.apiRecover(api.apiRecoveryGuard(api.route)).ServeHTTP(writer, request)
	var result any
	if err := json.Unmarshal(writer.body.Bytes(), &result); err != nil {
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
	return projectManagementResult(toolName, result), nil
}

func managementOperations() map[string]managementOperation {
	return map[string]managementOperation{
		"list_mcps":           {method: http.MethodGet, path: "/api/service-catalog"},
		"list_repositories":   {method: http.MethodGet, path: "/api/repositories"},
		"list_builds":         {method: http.MethodGet, path: "/api/builds"},
		"list_deployments":    {method: http.MethodGet, path: "/api/deployments"},
		"read_build_log":      {method: http.MethodGet, fields: []string{"buildId", "lines", "byteOffset", "lineOffset", "generation"}},
		"read_deployment_log": {method: http.MethodGet, fields: []string{"deploymentId", "lines", "byteOffset", "lineOffset", "generation"}},
		"build_mcp":           {method: http.MethodPost, path: "/api/builds", permission: authorization.PermissionDeploy, fields: []string{"repoId", "mcpId", "ref"}},
		"deploy_mcp":          {method: http.MethodPost, path: "/api/deployments", permission: authorization.PermissionDeploy, fields: []string{"repoId", "mcpId", "tag", "deploymentId"}},
		"create_pipeline":     {method: http.MethodPost, path: "/api/pipelines", permission: authorization.PermissionDeploy, fields: []string{"repoId", "mcpId", "ref"}},
		"retry_deployment":    {method: http.MethodPost, permission: authorization.PermissionDeploy, fields: []string{"deploymentId"}},
		"rollback_deployment": {method: http.MethodPost, permission: authorization.PermissionDeploy, fields: []string{"deploymentId"}},
		"publish_tools":       {method: http.MethodPost, permission: authorization.PermissionPublish, fields: []string{"publicationId"}},
	}
}

func decodeManagementArguments(raw json.RawMessage, allowed []string) (managementArguments, error) {
	var args managementArguments
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return args, errors.New("tool arguments must be a JSON object")
	}
	for field, value := range object {
		found := false
		for _, permitted := range allowed {
			if field == permitted {
				found = true
				break
			}
		}
		if !found || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return args, fmt.Errorf("unsupported or empty tool argument: %s", field)
		}
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return args, errors.New("tool arguments have invalid types")
	}
	return args, nil
}

func (args managementArguments) logQuery() (url.Values, error) {
	values := url.Values{}
	lines := 200
	if args.Lines != nil {
		lines = *args.Lines
	}
	if lines < 1 || lines > 2000 {
		return nil, errors.New("lines must be between 1 and 2000")
	}
	values.Set("lines", strconv.Itoa(lines))
	if args.ByteOffset != nil {
		if *args.ByteOffset < 0 {
			return nil, errors.New("byteOffset must be nonnegative")
		}
		values.Set("byteOffset", strconv.FormatInt(*args.ByteOffset, 10))
	}
	if args.LineOffset != nil {
		if *args.LineOffset < 0 {
			return nil, errors.New("lineOffset must be nonnegative")
		}
		if args.ByteOffset == nil {
			values.Set("offset", strconv.Itoa(*args.LineOffset))
		} else {
			values.Set("lineOffset", strconv.Itoa(*args.LineOffset))
		}
	}
	if args.Generation != "" {
		values.Set("generation", args.Generation)
	}
	if _, _, err := parseLogCursor(values); err != nil {
		return nil, err
	}
	return values, nil
}

// authorizeManagementPublication checks every actual source in the draft. A
// publication ID itself is not an MCP identity and cannot grant source access.
// The publishing handler calls this again against the exact draft it resolves.
func (api *API) authorizeManagementPublication(ctx context.Context, grant *authorization.Grant, publication contracts.ToolPublication) error {
	if grant == nil || !grant.AllowsPermission(authorization.PermissionPublish) {
		return errors.New("authorization code does not permit publish")
	}
	for _, draft := range publication.Draft {
		allowed, err := api.managementSourceAllowed(ctx, grant, draft.SourceServerID)
		if err != nil {
			return err
		}
		if !allowed {
			return errors.New("publication contains an MCP outside this authorization code's scope")
		}
	}
	return nil
}

func (api *API) managementSourceAllowed(ctx context.Context, grant *authorization.Grant, serverID string) (bool, error) {
	if api.plane == nil || grant == nil {
		return false, nil
	}
	// Persisted deployment provenance wins over a matching alias in the code.
	// This also resolves fixed multi-endpoint IDs to their owning MCP.
	if deployments := api.plane.Deployments(); deployments != nil {
		deployment, err := deployments.FindByServerID(ctx, serverID)
		if err != nil {
			return false, err
		}
		if deployment != nil {
			return grant.AllowsMCP(deployment.McpID), nil
		}
	}
	if catalog := api.plane.ServiceCatalog(); catalog != nil {
		if entry := catalog.Get(serverID); entry != nil {
			hasMCP := false
			for _, origin := range entry.Origins {
				if origin.McpID == "" {
					continue
				}
				hasMCP = true
				if !grant.AllowsMCP(origin.McpID) {
					return false, nil
				}
			}
			if hasMCP {
				return true, nil
			}
		}
	}
	// Locally hosted and external MCPs use their exact service/server IDs.
	_, known := api.plane.GetServerRaw(serverID)
	return known && grant.AllowsMCP(serverID), nil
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

// Model results intentionally omit runtime/env/manifest/authentication objects.
// Existing HTTP handlers still perform all validation, storage and scope checks.
func projectManagementResult(tool string, value any) any {
	if items, ok := value.([]any); ok {
		projected := make([]any, 0, len(items))
		for _, item := range items {
			projected = append(projected, projectManagementResult(tool, item))
		}
		return projected
	}
	object, ok := value.(map[string]any)
	if !ok {
		return value
	}
	switch tool {
	case "list_mcps":
		result := managementPick(object, "id", "displayName", "desiredState", "observedState", "error")
		if origins, ok := object["origins"].([]any); ok {
			filtered := make([]any, 0, len(origins))
			for _, origin := range origins {
				if fields, ok := origin.(map[string]any); ok {
					filtered = append(filtered, managementPick(fields, "type", "repoId", "mcpId", "subdir", "commit", "deploymentId"))
				}
			}
			result["origins"] = filtered
		}
		return result
	case "list_repositories":
		result := map[string]any{}
		if spec, ok := object["spec"].(map[string]any); ok {
			result["spec"] = managementPick(spec, "id", "displayName", "ref", "enabled")
		}
		if checkout, ok := object["checkout"].(map[string]any); ok {
			filtered := managementPick(checkout, "commit", "updatedAt", "syncedAt", "error")
			mcps := []any{}
			if entries, ok := checkout["mcps"].([]any); ok {
				for _, entry := range entries {
					if fields, ok := entry.(map[string]any); ok {
						mcps = append(mcps, managementPick(fields, "repoId", "id", "displayName", "subdir", "commit", "imageRepository"))
					}
				}
			}
			filtered["mcps"] = mcps
			result["checkout"] = filtered
		}
		return result
	case "list_builds", "build_mcp":
		return managementPick(object, "id", "repoId", "mcpId", "ref", "commit", "tag", "digest", "phase", "error", "createdAt", "startedAt", "finishedAt", "actions")
	case "list_deployments", "deploy_mcp", "retry_deployment", "rollback_deployment":
		return managementPick(object, "id", "repoId", "mcpId", "image", "digest", "manifestCommit", "driver", "state", "deployedAt", "updatedAt", "error", "actions")
	case "create_pipeline":
		return managementPick(object, "id", "repoId", "mcpId", "ref", "tag", "buildId", "deploymentId", "phase", "stage", "error", "createdAt", "startedAt", "finishedAt", "actions")
	case "publish_tools":
		result := managementPick(object, "id", "displayName", "enabled", "updatedAt")
		if active, ok := object["activeRevision"].(map[string]any); ok {
			result["activeRevision"] = managementPick(active, "revision", "publishedAt")
		}
		return result
	default:
		return value // Authorized log responses contain only lines and cursors.
	}
}

func managementPick(object map[string]any, keys ...string) map[string]any {
	result := make(map[string]any, len(keys))
	for _, key := range keys {
		if value, present := object[key]; present {
			result[key] = value
		}
	}
	return result
}
