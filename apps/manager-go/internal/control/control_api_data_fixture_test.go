package control

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/mcp-platform/contracts"
)

func seededDeployment() contracts.Deployment {
	return contracts.Deployment{
		ID: "dep-1", RepoID: "repo-1", McpID: "svc-1",
		Image:         "127.0.0.1:5000/mcp/svc-1:20250101-000000",
		Driver:        "docker",
		State:         contracts.DeploymentHealthy,
		InternalURL:   "http://10.0.0.5:8000",
		ContainerID:   "c-dep-1",
		DeployedAt:    "2025-01-01T00:00:00Z",
		UpdatedAt:     "2025-01-01T00:00:00Z",
		PreviousImage: "127.0.0.1:5000/mcp/svc-1:20241231-000000",
	}
}

func seededBuildJob() contracts.BuildJob {
	return contracts.BuildJob{
		ID: "job-1", RepoID: "repo-1", McpID: "svc-1", Ref: "main",
		ImageRepository: "127.0.0.1:5000/mcp/svc-1", Tag: "20250101-000000",
		Phase: contracts.BuildDone, CreatedAt: "2025-01-01T00:00:00Z",
	}
}

func seededPipeline() contracts.Pipeline {
	return contracts.Pipeline{
		ID: "pipe-1", RepoID: "repo-1", McpID: "svc-1",
		Phase: contracts.PipelineDone, CreatedAt: "2025-01-01T00:00:00Z",
	}
}

func seededPublication() contracts.ToolPublication {
	return contracts.ToolPublication{
		ID: "pub-1", DisplayName: "Pub One", Enabled: true,
		Draft: []contracts.ToolPublicationDraftBinding{
			{ExposedName: "echo", SourceServerID: "demo", SourceToolName: "echo"},
		},
		CreatedAt: "2025-01-01T00:00:00Z", UpdatedAt: "2025-01-01T00:00:00Z",
	}
}

func seededRepositorySpec() contracts.RepositorySpec {
	return contracts.RepositorySpec{
		ID: "repo-1", DisplayName: "Repo One",
		URL: "https://example.com/one.git", Auth: contracts.RepositoryAuthHTTPSToken,
		Ref: "main", Enabled: false, // disabled: a Put/Sync must never shell out to git here
	}
}

func writeDocument(t *testing.T, path string, document any) {
	t.Helper()
	data, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal %s: %v", path, err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
