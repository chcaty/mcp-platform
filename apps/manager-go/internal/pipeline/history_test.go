package pipeline

import (
	"context"
	"testing"

	"github.com/mcp-platform/contracts"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func TestHasActiveRespectsPhaseAndScope(t *testing.T) {
	for _, phase := range []contracts.PipelinePhase{contracts.PipelineQueued, contracts.PipelineBuilding, contracts.PipelineDeploying, contracts.PipelineCanceling, contracts.PipelineFailing, contracts.PipelineCanceled, contracts.PipelineDone, contracts.PipelineFailed} {
		t.Run(string(phase), func(t *testing.T) {
			store := docstore.NewFile("", func() Document {
				return Document{Pipelines: map[string]Record{"p": {Pipeline: contracts.Pipeline{RepoID: "repo", McpID: "mcp", Phase: phase}}}}
			}, nil)
			manager := New(Options{Store: store})
			active, err := manager.HasActive(context.Background(), "repo", nil)
			want := phase == contracts.PipelineQueued || phase == contracts.PipelineBuilding || phase == contracts.PipelineDeploying || phase == contracts.PipelineCanceling || phase == contracts.PipelineFailing
			if err != nil || active != want {
				t.Fatalf("%v %v; want %v", active, err, want)
			}
			for _, scope := range []struct {
				repo  string
				allow func(string) bool
			}{{"other", nil}, {"repo", func(string) bool { return false }}} {
				active, err := manager.HasActive(context.Background(), scope.repo, scope.allow)
				if err != nil || active {
					t.Fatalf("unauthorized active job: %v %v", active, err)
				}
			}
		})
	}
}
