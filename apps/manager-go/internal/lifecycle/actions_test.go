package lifecycle

import (
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestBuildActions(t *testing.T) {
	for _, phase := range []contracts.BuildPhase{contracts.BuildQueued, contracts.BuildCloning, contracts.BuildBuilding, contracts.BuildPushing, contracts.BuildCanceling, contracts.BuildDone, contracts.BuildFailed, contracts.BuildCanceled, "future"} {
		t.Run(string(phase), func(t *testing.T) {
			job := contracts.BuildJob{Phase: phase, ImageRepository: "registry/mcp", Tag: "v1"}
			actions := BuildActions(job)
			wantCancel := phase == contracts.BuildQueued || phase == contracts.BuildCloning || phase == contracts.BuildBuilding || phase == contracts.BuildPushing
			if actions.Cancel.Allowed != wantCancel {
				t.Errorf("cancel: %+v", actions.Cancel)
			}
			if actions.Retry.Allowed != (phase == contracts.BuildFailed || phase == contracts.BuildCanceled) {
				t.Errorf("retry: %+v", actions.Retry)
			}
			if actions.Deploy.Allowed != (phase == contracts.BuildDone) {
				t.Errorf("deploy: %+v", actions.Deploy)
			}
		})
	}
	for _, job := range []contracts.BuildJob{{Phase: contracts.BuildDone}, {Phase: contracts.BuildDone, ImageRepository: "registry/mcp"}, {Phase: contracts.BuildDone, Tag: "v1"}} {
		if action := BuildActions(job).Deploy; action.Allowed || action.Reason != "image_unavailable" {
			t.Errorf("incomplete image must not be deployable: %+v", action)
		}
	}
}

func TestDeploymentActions(t *testing.T) {
	for _, state := range []contracts.DeploymentState{contracts.DeploymentStarting, contracts.DeploymentHealthy, contracts.DeploymentUnhealthy, contracts.DeploymentError, contracts.DeploymentStopped, "future"} {
		t.Run(string(state), func(t *testing.T) {
			deployment := contracts.Deployment{RepoID: "repo", McpID: "mcp", Image: "mcp:v2", Runtime: &contracts.McpRuntimeSpec{}, State: state, PreviousImage: "mcp:v1"}
			actions := DeploymentActions(deployment)
			if actions.Retry.Allowed != (state == contracts.DeploymentError || state == contracts.DeploymentUnhealthy) {
				t.Errorf("retry: %+v", actions.Retry)
			}
			active := state == contracts.DeploymentStarting || state == contracts.DeploymentHealthy || state == contracts.DeploymentUnhealthy || state == contracts.DeploymentError
			if actions.Remove.Allowed != active {
				t.Errorf("remove: %+v", actions.Remove)
			}
			if actions.Rollback.Allowed != (active && state != contracts.DeploymentStarting) {
				t.Errorf("rollback: %+v", actions.Rollback)
			}
		})
	}
	for _, test := range []struct {
		name                    string
		mutate                  func(*contracts.Deployment)
		wantRetry, wantRollback bool
	}{
		{"missing image", func(d *contracts.Deployment) { d.Image = "" }, false, true},
		{"missing runtime", func(d *contracts.Deployment) { d.Runtime = nil }, false, false},
		{"no rollback target", func(d *contracts.Deployment) { d.PreviousImage = "" }, true, false},
		{"recorded revision", func(d *contracts.Deployment) {
			d.Runtime = nil
			d.PreviousRevision = &contracts.DeploymentRevision{RepoID: "repo", McpID: "mcp", Image: "mcp:v1", Runtime: &contracts.McpRuntimeSpec{}}
		}, false, true},
		{"foreign revision", func(d *contracts.Deployment) {
			d.PreviousRevision = &contracts.DeploymentRevision{RepoID: "other", McpID: "mcp", Image: "other:v1", Runtime: &contracts.McpRuntimeSpec{}}
		}, true, false},
		{"incomplete revision", func(d *contracts.Deployment) {
			d.PreviousRevision = &contracts.DeploymentRevision{RepoID: "repo", McpID: "mcp", Image: "mcp:v1"}
		}, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			deployment := contracts.Deployment{RepoID: "repo", McpID: "mcp", State: contracts.DeploymentError, Image: "mcp:v2", Runtime: &contracts.McpRuntimeSpec{}, PreviousImage: "mcp:v1"}
			test.mutate(&deployment)
			actions := DeploymentActions(deployment)
			if actions.Retry.Allowed != test.wantRetry || actions.Rollback.Allowed != test.wantRollback {
				t.Fatalf("actions: %+v", actions)
			}
		})
	}
}

func TestPipelineActions(t *testing.T) {
	for _, phase := range []contracts.PipelinePhase{contracts.PipelineQueued, contracts.PipelineBuilding, contracts.PipelineDeploying, contracts.PipelineCanceling, contracts.PipelineFailing, contracts.PipelineCanceled, contracts.PipelineDone, contracts.PipelineFailed, "future"} {
		action := PipelineActions(contracts.Pipeline{Phase: phase}).Retry
		if action.Allowed != (phase == contracts.PipelineFailed || phase == contracts.PipelineCanceled) || !action.Allowed && action.Reason == "" {
			t.Errorf("%s: %+v", phase, action)
		}
		cancel := PipelineActions(contracts.Pipeline{Phase: phase}).Cancel
		if cancel.Allowed != (phase == contracts.PipelineQueued || phase == contracts.PipelineBuilding) {
			t.Errorf("%s cancel: %+v", phase, cancel)
		}
	}
	if !PipelineActions(contracts.Pipeline{Phase: contracts.PipelineCanceling, Error: "cleanup failed"}).Cancel.Allowed {
		t.Fatal("failed cleanup must allow cancellation retry")
	}
}
