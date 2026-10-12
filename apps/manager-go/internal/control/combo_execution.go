package control

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/mcp-platform/contracts"
)

// pipelineWaitingBuildPhases are the build phases a pipeline keeps polling for.
var pipelineWaitingBuildPhases = map[contracts.BuildPhase]bool{
	contracts.BuildQueued:   true,
	contracts.BuildBuilding: true,
	contracts.BuildPushing:  true,
	contracts.BuildCloning:  true,
}

// run advances one pipeline from queued to done and returns the first error.
func (m *ComboManager) run(ctx context.Context, initial contracts.Pipeline) error {
	id := initial.ID
	setPhase := func(apply func(*contracts.Pipeline)) error {
		_, err := m.store.Mutate(ctx, func(document *PipelinesDocument) error {
			current, ok := document.Pipelines[id]
			if !ok {
				return nil
			}
			apply(&current)
			document.Pipelines[id] = current
			return nil
		})
		return err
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
		if err := setPhase(func(current *contracts.Pipeline) {
			current.Phase = contracts.PipelineBuilding
		}); err != nil {
			return err
		}
		build, err := m.builds.Trigger(ctx, initial.RepoID, initial.McpID, "")
		if err != nil {
			return fmt.Errorf("构建失败：%w", err)
		}
		if build == nil {
			return fmt.Errorf("构建失败：%s", "unknown")
		}
		buildID = build.ID
		if err := setPhase(func(current *contracts.Pipeline) {
			current.BuildID = build.ID
		}); err != nil {
			return err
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
		var err error
		artifact, err = m.builds.Job(ctx, buildID)
		if err != nil {
			return fmt.Errorf("读取原构建记录失败：%w", err)
		}
	}
	if artifact == nil || artifact.Manifest == nil || artifact.Tag != tag {
		return fmt.Errorf("构建记录缺少与镜像 tag 匹配的清单快照，请重新构建")
	}

	if err := setPhase(func(current *contracts.Pipeline) {
		current.Tag = tag
		current.BuildID = buildID
		current.Phase = contracts.PipelineDeploying
	}); err != nil {
		return err
	}
	if m.deployments == nil {
		return fmt.Errorf("部署失败：no deployment manager configured")
	}
	// The pipeline deploy request mirrors the TS deploy call, including the
	// `resume: Boolean(initial.tag)` hint: a retry that already produced a tag
	// must not repeat the pull and rollout the previous attempt completed.
	deployment, err := m.deployments.Deploy(ctx, PipelineDeployOptions{
		RepoID:       initial.RepoID,
		McpID:        initial.McpID,
		Tag:          tag,
		Digest:       artifact.Digest,
		Manifest:     artifact.Manifest,
		DeployID:     initial.DeployID,
		Resources:    initial.Resources,
		EnvOverrides: initial.EnvOverrides,
		VolumeSizes:  initial.VolumeSizes,
		Resume:       initial.Tag != "",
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
		current.FinishedAt = pipelineNowISO()
	}); err != nil {
		return err
	}
	m.settle(ctx, id, deployment)
	return nil
}

// fail records a pipeline failure and settles it.
func (m *ComboManager) fail(ctx context.Context, id string, cause error) {
	message := cause.Error()
	if _, err := m.store.Mutate(ctx, func(document *PipelinesDocument) error {
		current, ok := document.Pipelines[id]
		if !ok {
			return nil
		}
		current.Phase = contracts.PipelineFailed
		current.FinishedAt = pipelineNowISO()
		current.Error = message
		document.Pipelines[id] = current
		return nil
	}); err != nil {
		slog.Error("pipeline: cannot persist failure", "pipelineId", id, "error", err)
	}
	m.settle(ctx, id, nil)
}

// settle hands a terminal pipeline to the caller's hook.
//
// A hook failure is recorded on the terminal pipeline as "发布路由失败：…" and
// nowhere else: the build and the deploy really did finish, so failing the
// pipeline would misreport the work, while saying nothing would hide that the
// route snapshot the operator is waiting for never went out.
func (m *ComboManager) settle(ctx context.Context, id string, deployment *contracts.Deployment) {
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
		_, mutateErr := m.store.Mutate(ctx, func(document *PipelinesDocument) error {
			current, ok := document.Pipelines[id]
			if !ok || (current.Phase != contracts.PipelineDone && current.Phase != contracts.PipelineFailed) {
				return nil
			}
			current.Error = "发布路由失败：" + err.Error()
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
func (m *ComboManager) waitForBuild(ctx context.Context, buildID string) (*contracts.BuildJob, error) {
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
