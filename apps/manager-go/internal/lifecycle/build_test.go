package lifecycle

import (
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestBuildRetryRef(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for _, test := range []struct {
		name, ref, commit, want string
		wantErr                 bool
	}{
		{"explicit SHA", a, b, a, false},
		{"resolved default", "", b, b, false},
		{"resolved branch", "main", b, b, false},
		{"failed before resolving", "main", "", "main", false},
		{"legacy unresolved default", "", "", "", false},
		{"invalid persisted commit", "", "main", "", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ref, err := BuildRetryRef(contracts.BuildJob{Ref: test.ref, Commit: test.commit})
			if (err != nil) != test.wantErr || ref != test.want {
				t.Fatalf("BuildRetryRef = %q, %v; want %q, error %t", ref, err, test.want, test.wantErr)
			}
		})
	}
}

func TestBuildRetryRefUsesLegacyManifestCommit(t *testing.T) {
	commit := strings.Repeat("b", 40)
	job := contracts.BuildJob{RepoID: "repo", McpID: "svc", Manifest: &contracts.CatalogMcp{RepoID: "repo", ID: "svc", Commit: commit}}
	if ref, err := BuildRetryRef(job); err != nil || ref != commit {
		t.Fatalf("legacy manifest commit = %q, %v", ref, err)
	}
	job.Manifest.ID = "other"
	if _, err := BuildRetryRef(job); err == nil {
		t.Fatal("a different MCP supplied the retry commit")
	}
}
