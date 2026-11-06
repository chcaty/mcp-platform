package lifecycle

import "github.com/mcp-platform/contracts"

// DeploymentOwner identifies one repository MCP behind a deployment ID.
type DeploymentOwner struct {
	RepoID string `json:"repoId,omitempty"`
	McpID  string `json:"mcpId,omitempty"`
}

// OwnerOf returns the current owner, or the empty owner for an unclaimed ID.
func OwnerOf(d *contracts.Deployment) DeploymentOwner {
	if d == nil {
		return DeploymentOwner{}
	}
	return DeploymentOwner{RepoID: d.RepoID, McpID: d.McpID}
}
