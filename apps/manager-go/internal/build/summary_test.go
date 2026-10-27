package build

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

func TestRepositorySummaryCoversHistoryAndScope(t *testing.T) {
	jobs := map[string]contracts.BuildJob{}
	for i := 0; i < 70; i++ {
		id := fmt.Sprintf("job-%03d", i)
		jobs[id] = contracts.BuildJob{ID: id, RepoID: "repo", McpID: "busy", CreatedAt: fmt.Sprintf("%03d", i), Phase: contracts.BuildFailed}
	}
	jobs["old"] = contracts.BuildJob{ID: "old", RepoID: "repo", McpID: "quiet", CreatedAt: "000", Phase: contracts.BuildDone, SourceRevision: "quiet-source", Manifest: &contracts.CatalogMcp{DisplayName: "original"}}
	jobs["cloning"] = contracts.BuildJob{ID: "cloning", RepoID: "repo", McpID: "busy", CreatedAt: "999", Phase: contracts.BuildCloning}
	jobs["denied"] = contracts.BuildJob{ID: "denied", RepoID: "repo", McpID: "denied", Phase: contracts.BuildQueued}
	jobs["other"] = contracts.BuildJob{ID: "other", RepoID: "other", McpID: "quiet", Phase: contracts.BuildQueued}
	store := database.NewFileDocStore("", func() BuildsDocument { return BuildsDocument{Jobs: jobs} }, nil)
	m := NewManager(ManagerOptions{Store: store})
	query := []contracts.CatalogMcp{{ID: "quiet", RepoID: "repo", SourceRevision: "quiet-source"}, {ID: "busy", RepoID: "repo"}}
	summary, err := m.RepositorySummary(context.Background(), "repo", query, nil, func(id string) bool { return id != "denied" })
	if err != nil {
		t.Fatal(err)
	}
	if summary.Count != 72 || !summary.Active || summary.Current["quiet"].ID != "old" || summary.Latest["busy"].ID != "cloning" {
		t.Fatalf("summary: %+v", summary)
	}
	if _, ok := summary.Latest["denied"]; ok {
		t.Fatal("unauthorized history included")
	}
	job := summary.Latest["quiet"]
	job.Manifest.DisplayName = "changed"
	original, err := m.Job(context.Background(), "old")
	if err != nil || original.Manifest.DisplayName != "original" {
		t.Fatal("summary aliases stored data")
	}
}

func TestRepositorySummaryPinsDeploymentArtifacts(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	otherDigest := "sha256:" + strings.Repeat("b", 64)
	jobs := map[string]contracts.BuildJob{
		"a": {ID: "a", RepoID: "repo", McpID: "mcp", ImageRepository: "registry.test/mcp", Tag: "latest", Digest: digest, Commit: "old", SourceRevision: "source", Phase: contracts.BuildDone},
		"b": {ID: "b", RepoID: "repo", McpID: "mcp", ImageRepository: "registry.test/mcp", Tag: "latest", Digest: otherDigest, Commit: "new", SourceRevision: "changed", Phase: contracts.BuildDone},
		"c": {ID: "c", RepoID: "repo", McpID: "foreign", ImageRepository: "registry.test/mcp", Digest: digest, Commit: "old", Phase: contracts.BuildDone},
	}
	store := database.NewFileDocStore("", func() BuildsDocument { return BuildsDocument{Jobs: jobs} }, nil)
	m := NewManager(ManagerOptions{Store: store})
	deployments := []contracts.Deployment{
		{ID: "pinned", RepoID: "repo", McpID: "mcp", Image: "registry.test/mcp:latest", Digest: digest, ManifestCommit: "old"},
		{ID: "canonical", RepoID: "repo", McpID: "mcp", Image: "registry.test/mcp@" + digest, ManifestCommit: "old"},
		{ID: "tag-only", RepoID: "repo", McpID: "mcp", Image: "registry.test/mcp:latest", ManifestCommit: "old"},
		{ID: "wrong-commit", RepoID: "repo", McpID: "mcp", Image: "registry.test/mcp:latest", Digest: digest, ManifestCommit: "new"},
		{ID: "wrong-repository", RepoID: "repo", McpID: "mcp", Image: "other.test/mcp:latest", Digest: digest},
		{ID: "conflicting-digest", RepoID: "repo", McpID: "mcp", Image: "registry.test/mcp@" + digest, Digest: otherDigest},
	}
	summary, err := m.RepositorySummary(context.Background(), "repo", nil, deployments, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(summary.Deployed) != 2 || summary.Deployed["pinned"].ID != "a" || summary.Deployed["canonical"].ID != "a" {
		t.Fatalf("artifacts: %+v", summary.Deployed)
	}
}

func TestCompareSource(t *testing.T) {
	for _, test := range []struct {
		name, source, built, commit, buildCommit string
		want                                     string
	}{
		{"same fingerprint across commits", "same", "same", "new", "old", "current"},
		{"changed fingerprint", "new", "old", "same", "same", "outdated"},
		{"legacy identical commit", "", "", "same", "same", "current"},
		{"legacy different commit", "", "", "new", "old", "unknown"},
		{"empty identity", "", "", "", "", "unknown"},
	} {
		t.Run(test.name, func(t *testing.T) {
			mcp := contracts.CatalogMcp{SourceRevision: test.source, Commit: test.commit}
			job := contracts.BuildJob{Phase: contracts.BuildDone, SourceRevision: test.built, Commit: test.buildCommit}
			if got := CompareSource(&mcp, &job); got != test.want {
				t.Fatalf("%s, want %s", got, test.want)
			}
		})
	}
}
