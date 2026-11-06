package adminapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestBuildAndPipelineRequireFullSourceCommit(t *testing.T) {
	fixture := newAPIFixture(t, false)
	commit := strings.Repeat("a", 40)
	for _, endpoint := range []string{"/api/builds", "/api/pipelines"} {
		t.Run(endpoint, func(t *testing.T) {
			bad := do(t, fixture.api, http.MethodPost, endpoint, `{"repoId":"repo-1","mcpId":"svc-1","ref":"main"}`)
			if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "full Git commit hash") {
				t.Fatalf("invalid ref = %d %s", bad.Code, bad.Body.String())
			}
			created := do(t, fixture.api, http.MethodPost, endpoint, `{"repoId":"repo-1","mcpId":"svc-1","ref":"`+commit+`"}`)
			if created.Code != http.StatusOK {
				t.Fatalf("pinned request = %d %s", created.Code, created.Body.String())
			}
			job := decodeObject(t, created)
			if got := job["ref"]; got != commit {
				t.Fatalf("queued source ref = %v, want %s", got, commit)
			}
			id, _ := job["id"].(string)
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				if endpoint == "/api/builds" {
					current, err := fixture.plane.Builds().Job(context.Background(), id)
					if err == nil && current != nil && (current.Phase == contracts.BuildDone || current.Phase == contracts.BuildFailed || current.Phase == contracts.BuildCanceled) {
						return
					}
				} else {
					current, err := fixture.plane.Pipelines().Get(context.Background(), id)
					if err == nil && current != nil && (current.Phase == contracts.PipelineDone || current.Phase == contracts.PipelineFailed) {
						return
					}
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatalf("%s job %s did not settle", endpoint, id)
		})
	}
}

func TestBuildAndPipelineRejectBlankSource(t *testing.T) {
	fixture := newAPIFixture(t, false)
	for _, endpoint := range []string{"/api/builds", "/api/pipelines"} {
		for _, body := range []string{`{"repoId":"","mcpId":"svc"}`, `{"repoId":"repo","mcpId":"  "}`} {
			response := do(t, fixture.api, http.MethodPost, endpoint, body)
			if response.Code != http.StatusBadRequest {
				t.Errorf("POST %s %s = %d, want 400", endpoint, body, response.Code)
			}
		}
	}
}
