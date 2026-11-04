import { Hammer } from "lucide-react";
import type { BuildJob } from "../../../model";
import { LogDialog } from "../../../components/log-dialog";
import { EmptyState } from "../../../components/empty-state";
import { StatePill } from "../../../components/state-pill";
import { LOG_WINDOW_NOTICE } from "../log-tailing";
import { PHASE_LABELS, statusTone } from "../repository-status";
import { BuildRecordCard } from "./build-record";
import { useBuildLog, type BuildLogReader } from "./use-build-log";

/** Build history composes record actions and one shared log reader. */
export function BuildsPanel({ jobs, busy, onDeploy, onRetry, onCancel, readLog, canManage = true }: {
  jobs: BuildJob[];
  busy: boolean;
  onDeploy: (job: BuildJob) => void;
  onRetry?: (job: BuildJob) => void;
  onCancel?: (job: BuildJob) => void;
  canManage?: boolean;
  /** Reads the log lines after `offset`, so the popup can be tailed. */
  readLog: BuildLogReader;
}) {
  const { liveJob, running, logLines, logBusy, logError, openLog, closeLog } = useBuildLog(jobs, readLog);

  if (jobs.length === 0) {
    return <EmptyState icon={Hammer} title="还没有构建任务" text="前往仓库的“服务”页签选择要构建的 MCP。构建成功后，本页会保留构建记录并提供部署入口。" />;
  }

  return <div className="flex flex-col gap-3">
    {jobs.map((job) => <BuildRecordCard key={job.id} job={job} busy={busy} onDeploy={onDeploy} onRetry={onRetry} onCancel={onCancel} onOpenLog={openLog} canManage={canManage} />)}
    <LogDialog
      open={Boolean(liveJob)}
      onClose={closeLog}
      kicker="构建日志"
      title={liveJob?.mcpId ?? ""}
      subtitle={liveJob ? `${liveJob.repoId} · ${liveJob.commit ? `commit ${liveJob.commit.slice(0, 12)}` : liveJob.ref || "—"}` : undefined}
      status={liveJob && <StatePill tone={statusTone(liveJob.phase)} className="self-start px-2 text-xs">{PHASE_LABELS[liveJob.phase] ?? liveJob.phase}</StatePill>}
      lines={logLines}
      busy={logBusy}
      placeholder={logError ? `读取构建日志失败：${logError}` : logBusy ? "读取日志…" : running ? "等待输出…" : "暂无日志输出。"}
      footer={`${logError ? `读取失败：${logError} · ` : ""}${LOG_WINDOW_NOTICE}${liveJob?.finishedAt ? ` · 结束于 ${new Date(liveJob.finishedAt).toLocaleString()}` : ""}`}
    />
  </div>;
}
