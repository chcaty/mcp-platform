package build

import (
	"context"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

// BuildsDocument is the persisted build state.
type BuildsDocument struct {
	Version int                           `json:"version"`
	Jobs    map[string]contracts.BuildJob `json:"jobs"`
}

// CreateDefaultBuilds returns the empty build document.
func CreateDefaultBuilds() BuildsDocument {
	return BuildsDocument{Version: 1, Jobs: map[string]contracts.BuildJob{}}
}

// NormalizeBuildsDocument repairs a partially persisted build document.
func NormalizeBuildsDocument(value BuildsDocument) BuildsDocument {
	jobs := value.Jobs
	if jobs == nil {
		jobs = map[string]contracts.BuildJob{}
	}
	return BuildsDocument{Version: 1, Jobs: jobs}
}

// BuildInterruptedMessage is recorded on a job whose build was in flight when
// the Manager process died.
//
// The solve was owned by a gateway session that died with that process: its
// status stream, digest and progress are gone with it, and BuildKit does not
// expose a completed solve's response after the fact. The job is therefore
// closed out as interrupted rather than left in `building` forever. Re-running
// is cheap: the persistent BuildKit cache means a retry re-exports and
// re-pushes the already-built layers instead of rebuilding the image.
const BuildInterruptedMessage = "Manager 重启导致本次构建中断，构建结果无法从 BuildKit 恢复；请重试（BuildKit 缓存持久，重跑只重新导出/推送，不会全量重建）。"

// terminalBuildPhases are the phases a job never leaves on its own; startup
// recovery must not touch them.
var terminalBuildPhases = map[contracts.BuildPhase]bool{
	contracts.BuildDone:     true,
	contracts.BuildFailed:   true,
	contracts.BuildCanceled: true,
}

// PrepareRecovery reconciles persisted jobs against this fresh process before
// the HTTP API starts serving.
//
// The work queue lives in memory only, so a restart strands every persisted job
// it held: a `queued` job is never picked up again and an in-flight job stays
// `building` forever, which the console renders as a build that can never end.
// Jobs that never started are safe to re-enqueue; jobs that were in flight are
// closed out as interrupted, because the gateway session that owned them died
// with the previous Manager (see BuildInterruptedMessage).
func (m *Manager) PrepareRecovery(ctx context.Context) error {
	if err := database.EnsureLoaded(ctx, m.store); err != nil {
		return err
	}
	var interrupted []string
	if _, err := m.store.Mutate(ctx, func(document *BuildsDocument) error {
		now := nowISO()
		for id, job := range document.Jobs {
			if terminalBuildPhases[job.Phase] {
				continue
			}
			if job.Phase == contracts.BuildQueued {
				continue
			}
			if job.Phase == contracts.BuildCanceling {
				job.Phase = contracts.BuildCanceled
				job.FinishedAt = now
				document.Jobs[id] = job
				continue
			}
			job.Phase = contracts.BuildFailed
			job.FinishedAt = now
			job.Error = BuildInterruptedMessage
			document.Jobs[id] = job
			interrupted = append(interrupted, id)
		}
		return nil
	}); err != nil {
		return err
	}
	// Log after persisting: the store mutation is a snapshot, so writing from
	// inside the mutator could log a job whose write then fails.
	for _, id := range interrupted {
		m.appendLog(id, "[build] interrupted: "+BuildInterruptedMessage+"\n")
	}
	resumable, err := m.pending.IDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range resumable {
		if m.queue.Queued(id) {
			continue
		}
		m.appendLog(id, "[build] re-queued after Manager restart\n")
		m.queue.Enqueue(id)
	}
	return nil
}
