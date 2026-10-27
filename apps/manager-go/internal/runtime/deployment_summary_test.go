package runtime

import (
	"context"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

func TestRepositorySummaryPrefersRunningAndFiltersCounts(t *testing.T) {
	store := database.NewFileDocStore("", func() DeploymentsDocument {
		return DeploymentsDocument{Deployments: map[string]contracts.Deployment{
			"running": {ID: "running", RepoID: "repo", McpID: "mcp", State: contracts.DeploymentHealthy, UpdatedAt: "2020", Pods: []contracts.DeploymentPod{{URL: "original"}}},
			"failed":  {ID: "failed", RepoID: "repo", McpID: "mcp", State: contracts.DeploymentError, UpdatedAt: "2021"},
			"stopped": {ID: "stopped", RepoID: "repo", McpID: "mcp", State: contracts.DeploymentStopped, UpdatedAt: "2022"},
			"denied":  {ID: "denied", RepoID: "repo", McpID: "other", State: contracts.DeploymentStarting},
			"foreign": {ID: "foreign", RepoID: "other", McpID: "mcp", State: contracts.DeploymentStarting},
		}}
	}, nil)
	m := &DeploymentManager{store: store}
	summary, err := m.RepositorySummary(context.Background(), "repo", func(id string) bool { return id == "mcp" })
	if err != nil {
		t.Fatal(err)
	}
	if summary.Count != 3 || summary.Active || summary.Latest["mcp"].ID != "stopped" || summary.Running["mcp"].ID != "running" {
		t.Fatalf("%+v", summary)
	}
	deployment := summary.Running["mcp"]
	deployment.Pods[0].URL = "changed"
	original, err := m.Get(context.Background(), "running")
	if err != nil || original.Pods[0].URL != "original" {
		t.Fatal("summary aliases stored data")
	}
}
