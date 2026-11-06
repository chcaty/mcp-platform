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

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/mcp-platform/manager/internal/managementmcp"
)

var managementEntityID = regexp.MustCompile(managementmcp.IdentifierPattern)
var managementImageTag = regexp.MustCompile(managementmcp.ImageTagPattern)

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

// request translates the model tool into a fixed management route. Only
// validated identifiers can be interpolated into an internal request path.
func (args managementArguments) request(ctx context.Context, toolName string) (*http.Request, error) {
	method := http.MethodGet
	var path string
	var body map[string]any
	switch toolName {
	case "list_mcps":
		path = "/api/service-catalog"
	case "list_repositories":
		path = "/api/repositories"
	case "list_builds":
		path = "/api/builds"
	case "list_deployments":
		path = "/api/deployments"
	case "build_mcp", "create_pipeline", "deploy_mcp":
		method = http.MethodPost
		if !managementEntityID.MatchString(args.RepoID) || !managementEntityID.MatchString(args.McpID) {
			return nil, errors.New("repoId and mcpId must be valid identifiers")
		}
		body = map[string]any{"repoId": args.RepoID, "mcpId": args.McpID}
		if toolName == "deploy_mcp" {
			path = "/api/deployments"
			if !managementImageTag.MatchString(args.Tag) {
				return nil, errors.New("tag must be a valid built image tag")
			}
			body["tag"] = args.Tag
			if args.DeploymentID != "" {
				body["id"] = args.DeploymentID
			}
		} else {
			path = "/api/builds"
			if toolName == "create_pipeline" {
				path = "/api/pipelines"
			}
			if !plumbing.IsHash(args.Ref) {
				return nil, errors.New("ref must be a full Git commit hash")
			}
			body["ref"] = args.Ref
		}
	case "read_build_log":
		if !managementEntityID.MatchString(args.BuildID) {
			return nil, errors.New("buildId must be a valid identifier")
		}
		path = "/api/builds/" + args.BuildID + "/log"
	case "read_deployment_log", "retry_deployment", "rollback_deployment":
		if args.DeploymentID == "" {
			return nil, errors.New("deploymentId is required")
		}
		suffix := "/log"
		if toolName == "retry_deployment" {
			method = http.MethodPost
			suffix = "/retry"
		} else if toolName == "rollback_deployment" {
			method = http.MethodPost
			suffix = "/rollback"
		}
		path = "/api/deployments/" + args.DeploymentID + suffix
	case "publish_tools":
		if !managementEntityID.MatchString(args.PublicationID) {
			return nil, errors.New("publicationId must be a valid identifier")
		}
		method, path = http.MethodPost, "/api/tool-publications/"+args.PublicationID+"/publish"
	default:
		return nil, errors.New("unknown management tool")
	}
	if toolName == "read_build_log" || toolName == "read_deployment_log" {
		query, err := args.logQuery()
		if err != nil {
			return nil, err
		}
		path += "?" + query.Encode()
	}
	var payload []byte
	var err error
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			return nil, errors.New("management arguments could not be encoded")
		}
	}
	request, err := http.NewRequestWithContext(ctx, method, path, bytes.NewReader(payload))
	if err != nil {
		return nil, errors.New("management request could not be created")
	}
	request.Header.Set("Content-Type", "application/json")
	return request, nil
}

func decodeManagementArguments(raw json.RawMessage, tool managementmcp.Tool) (managementArguments, error) {
	var args managementArguments
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return args, errors.New("tool arguments must be a JSON object")
	}
	for field, value := range object {
		if !tool.AllowsArgument(field) || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return args, fmt.Errorf("unsupported or empty tool argument: %s", field)
		}
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return args, errors.New("tool arguments have invalid types")
	}
	if _, supplied := object["deploymentId"]; supplied && !managementEntityID.MatchString(args.DeploymentID) {
		return args, errors.New("deploymentId must be a valid identifier")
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
