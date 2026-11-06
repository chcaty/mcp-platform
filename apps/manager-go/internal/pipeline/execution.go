package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/mcp-platform/contracts"
)

// pipelineWaitingBuildPhases are the build phases a pipeline keeps polling for.
var pipelineWaitingBuildPhases = map[contracts.BuildPhase]bool{
	contracts.BuildQueued:    true,
	contracts.BuildBuilding:  true,
	contracts.BuildPushing:   true,
	contracts.BuildCloning:   true,
	contracts.BuildCanceling: true,
}

// run advances one pipeline from queued to done and returns the first error.
func (m *Manager) run(ctx context.Context, initial Record) error {
	id := initial.ID
	setPhase := func(apply func(*contracts.Pipeline)) error {
		return m.advance(ctx, id, apply)
	}

	// Resume point: when this pipeline carries the tag of a previous run that
	// failed during deployment, skip the build and deploy that image again.
	tag := initial.Tag
	buildID := initial.BuildID
	var artifact *contracts.BuildJob
	if tag == "" {
		if m.builds == nil {
			return fmt.Errorf("构建失败：no build manager configured")
		}
		if buildID == "" {
			buildID = uuid.NewString()
			initial.BuildID = buildID
		}
		if err := setPhase(func(current *contracts.Pipeline) {
			current.Phase = contracts.PipelineBuilding
			current.Stage = "build"
			current.BuildID = buildID
		}); err != nil {
			return err
		}
		build, err := m.builds.TriggerWithID(ctx, buildID, initial.RepoID, initial.McpID, initial.Ref, initial.PipIndexPreset)
		if err != nil {
			return fmt.Errorf("构建失败：%w", err)
		}
		if build == nil || build.ID != buildID {
			return fmt.Errorf("构建失败：%s", "unknown")
		}

		job, err := m.waitForBuild(ctx, build.ID)
		if err != nil {
			return err
		}
		if job == nil || job.Phase != contracts.BuildDone {
			return fmt.Errorf("构建失败：%s", buildFailureReason(job))
		}
		if job.Tag == "" {
			return fmt.Errorf("构建完成但未产生镜像 tag")
		}
		tag = job.Tag
		artifact = job
	}
	if artifact == nil {
		if m.builds == nil {
			return fmt.Errorf("读取原构建记录失败：no build manager configured")
		}
		var err error
		artifact, err = m.builds.Job(ctx, buildID)
		if err != nil {
			return fmt.Errorf("读取原构建记录失败：%w", err)
		}
	}
	if !completedArtifact(initial.Pipeline, artifact) || artifact.Tag != tag {
		return fmt.Errorf("构建产物与流水线不匹配或缺少有效镜像 digest，请重新构建")
	}

	if err := setPhase(func(current *contracts.Pipeline) {
		current.Tag = tag
		current.BuildID = buildID
		current.Phase = contracts.PipelineDeploying
		current.Stage = "deploy"
	}); err != nil {
		return err
	}
	if m.deployments == nil {
		return fmt.Errorf("部署失败：no deployment manager configured")
	}
	// The pipeline deploy request mirrors the TS deploy call, including the
	// `resume: Boolean(initial.tag)` hint: a retry that already produced a tag
	// must not repeat the pull and rollout the previous attempt completed.
	deployment, err := m.deployments.Deploy(ctx, DeploymentRequest{
		RepoID:         initial.RepoID,
		McpID:          initial.McpID,
		Tag:            tag,
		Digest:         artifact.Digest,
		Manifest:       artifact.Manifest,
		DeployID:       initial.DeployID,
		ExpectedTarget: initial.ExpectedTarget,
		Resources:      initial.Resources,
		EnvOverrides:   initial.EnvOverrides,
		VolumeSizes:    initial.VolumeSizes,
		Resume:         initial.Tag != "",
	})
	if err != nil {
		return fmt.Errorf("部署失败：%w", err)
	}
	if deployment == nil {
		return fmt.Errorf("部署失败：%s", "unknown")
	}
	if deployment.State == contracts.DeploymentError {
		return fmt.Errorf("部署失败：%s", deploymentFailureReason(deployment))
	}

	if err := setPhase(func(current *contracts.Pipeline) {
		current.DeploymentID = deployment.ID
		current.Phase = contracts.PipelineDone
		current.Stage = "publish"
		current.FinishedAt = pipelineNowISO()
	}); err != nil {
		return err
	}
	m.settle(ctx, id, deployment)
	return nil
}

// fail records a pipeline failure and settles it.
func (m *Manager) fail(ctx context.Context, id string, cause error) {
	message := cause.Error()
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	changed := false
	if _, err := m.mutate(writeCtx, id, func(current *Record) (*Record, error) {
		if current == nil || current.Phase == contracts.PipelineCanceling || current.Phase == contracts.PipelineFailing || pipelineTerminalPhases[current.Phase] {
			return current, nil
		}
		if current.Phase == contracts.PipelineBuilding && current.BuildID != "" {
			current.Phase = contracts.PipelineFailing
			current.Stage = "build"
		} else {
			current.Phase = contracts.PipelineFailed
			current.FinishedAt = pipelineNowISO()
		}
		current.Error = message
		changed = true
		return current, nil
	}); err != nil {
		slog.Error("pipeline: cannot persist failure", "pipelineId", id, "error", err)
		return
	}
	if changed {
		current, err := m.Get(writeCtx, id)
		if err != nil {
			slog.Error("pipeline: cannot read failure outcome", "pipelineId", id, "error", err)
			return
		}
		if current != nil && current.Phase == contracts.PipelineFailing {
			m.finishFailure(ctx, id)
		} else {
			m.settle(context.WithoutCancel(ctx), id, nil)
		}
	}
}

// settle hands a terminal pipeline to the caller's hook.
//
// A hook failure marks the pipeline failed while retaining the built image and
// healthy deployment. Retry then resumes with the same artifact and republishes
// the route without rebuilding.
func (m *Manager) settle(ctx context.Context, id string, deployment *contracts.Deployment) {
	// Terminal publication/audit must finish before queue shutdown closes shared
	// resources. Detach the worker's stop signal, retaining a bounded budget.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	pipeline, err := m.Get(ctx, id)
	if err != nil {
		slog.Error("pipeline: cannot load settled pipeline", "pipelineId", id, "error", err)
		return
	}
	if pipeline == nil {
		return
	}
	m.mu.Lock()
	hook := m.onSettled
	m.mu.Unlock()
	if hook == nil {
		return
	}
	if err := hook(ctx, *pipeline, deployment); err != nil {
		slog.Error("pipeline: the settled hook failed", "pipelineId", id, "error", err)
		_, mutateErr := m.store.Mutate(ctx, func(document *Document) error {
			current, ok := document.Pipelines[id]
			if !ok || (current.Phase != contracts.PipelineDone && current.Phase != contracts.PipelineFailed) {
				return nil
			}
			current.Error = "发布路由失败：" + err.Error()
			current.Stage = "publish"
			current.Phase = contracts.PipelineFailed
			document.Pipelines[id] = current
			return nil
		})
		if mutateErr != nil {
			slog.Error("pipeline: cannot record the settle failure", "pipelineId", id, "error", mutateErr)
		}
	}
}

// waitForBuild polls a build job until it leaves the waiting phases. A build
// that outlives the configured timeout is reported as a failed job carrying
// "build timed out", mirroring the TS result.
func (m *Manager) waitForBuild(ctx context.Context, buildID string) (*contracts.BuildJob, error) {
	deadline := time.Now().Add(m.buildTimeout)
	for time.Now().Before(deadline) {
		job, err := m.builds.Job(ctx, buildID)
		if err != nil {
			return nil, fmt.Errorf("构建失败：%w", err)
		}
		if job == nil {
			return nil, nil
		}
		if !pipelineWaitingBuildPhases[job.Phase] {
			return job, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(m.pollInterval):
		}
	}
	return &contracts.BuildJob{Phase: contracts.BuildFailed, Error: "build timed out"}, nil
}

// buildFailureReason mirrors the TS `job?.error ?? job?.phase ?? "unknown"`.
func buildFailureReason(job *contracts.BuildJob) string {
	if job == nil {
		return "unknown"
	}
	if job.Error != "" {
		return job.Error
	}
	if job.Phase != "" {
		return string(job.Phase)
	}
	return "unknown"
}

// deploymentFailureReason mirrors the TS `deployment.error ?? "unknown"`.
func deploymentFailureReason(deployment *contracts.Deployment) string {
	if deployment == nil || deployment.Error == "" {
		return "unknown"
	}
	return deployment.Error
}
