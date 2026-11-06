package pipeline

import (
	"context"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/lifecycle"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

// Record adds worker-only state to the public pipeline in the same persisted row.
type Record struct {
	contracts.Pipeline
	ExpectedTarget *lifecycle.DeploymentOwner `json:"expectedTarget,omitempty"`
}

func (r *Record) job() *contracts.Pipeline {
	if r == nil {
		return nil
	}
	return &r.Pipeline
}

// Document is the persisted pipeline state.
type Document struct {
	Version   int               `json:"version"`
	Pipelines map[string]Record `json:"pipelines"`
}

// DefaultDocument returns the empty pipeline document.
func DefaultDocument() Document {
	return Document{Version: 1, Pipelines: map[string]Record{}}
}

// NormalizeDocument repairs a partially persisted pipeline document.
func NormalizeDocument(value Document) Document {
	pipelines := value.Pipelines
	if pipelines == nil {
		pipelines = map[string]Record{}
	}
	return Document{Version: 1, Pipelines: pipelines}
}

// PipelineInterruptedMessage is recorded on a pipeline that was mid-flight when
// the Manager process died.
//
// The pipeline was advanced by an in-process await chain, which is gone with
// the process; the record is closed out so it cannot stay building/deploying
// forever. Retrying resumes from the recorded tag when the build had already
// produced one, so a pipeline that died during deployment never rebuilds.
const PipelineInterruptedMessage = "Manager 重启导致流水线中断；请重试（镜像已构建完成时将从部署阶段继续，不会重新构建）。"

// pipelineTerminalPhases are the phases a pipeline never leaves on its own.
var pipelineTerminalPhases = map[contracts.PipelinePhase]bool{
	contracts.PipelineDone:     true,
	contracts.PipelineFailed:   true,
	contracts.PipelineCanceled: true,
}

// PrepareRecovery reconciles persisted pipelines against this fresh process at
// startup.
//
// The queue is in memory only, so without this a restart strands every
// persisted pipeline in a non-terminal phase. Pipelines that never started are
// re-enqueued; pending cancellations resume child cleanup. Other pipelines that
// were mid-flight are closed out as failed, which
// the retry path then resumes from the recorded tag where possible.
func (m *Manager) PrepareRecovery(ctx context.Context) error {
	if err := statestore.EnsureLoaded(ctx, m.store); err != nil {
		return err
	}
	artifacts, err := m.recoverChildren(ctx)
	if err != nil {
		return err
	}
	if _, err := m.store.Mutate(ctx, func(document *Document) error {
		now := pipelineNowISO()
		for id, pipeline := range document.Pipelines {
			if pipeline.Stage == "" {
				switch pipeline.Phase {
				case contracts.PipelineBuilding, contracts.PipelineFailing:
					pipeline.Stage = "build"
				case contracts.PipelineDeploying:
					pipeline.Stage = "deploy"
				}
				if pipeline.Stage != "" {
					document.Pipelines[id] = pipeline
				}
			}
			if artifact, ok := artifacts[id]; ok {
				pipeline.Tag = artifact.Tag
				document.Pipelines[id] = pipeline
			}
			if pipelineTerminalPhases[pipeline.Phase] {
				continue
			}
			if pipeline.Phase == contracts.PipelineQueued || pipeline.Phase == contracts.PipelineCanceling || pipeline.Phase == contracts.PipelineFailing {
				continue
			}
			pipeline.Phase = contracts.PipelineFailed
			pipeline.FinishedAt = now
			pipeline.Error = PipelineInterruptedMessage
			document.Pipelines[id] = pipeline
		}
		return nil
	}); err != nil {
		return err
	}
	resumable, err := m.pending.IDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range resumable {
		if m.queue.Queued(id) {
			continue
		}
		m.queue.Enqueue(id)
	}
	return nil
}
