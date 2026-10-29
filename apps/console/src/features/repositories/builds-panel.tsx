import { useEffect, useRef, useState } from "react";
import { Hammer, RefreshCw, Rocket, ScrollText, Square } from "lucide-react";
import type { BuildJob } from "../../model";
import { buildActions } from "./actions";
import { cx } from "../../components/common";
import { LogDialog } from "../../components/log-dialog";
import { EmptyState } from "../../components/empty-state";
import { appendLogWindow, LOG_WINDOW_NOTICE, readLogPages, type ByteLogCursor, type LogSlice } from "./log-tailing";
import { PHASE_LABELS, statusPillClass } from "./repository-status";

const TERMINAL_BUILD_PHASES: ReadonlySet<string> = new Set(["done", "failed", "canceled"]);
/** Log tail cadence while the record is still running (same as the task popup). */
const LOG_POLL_MS = 1_200;

/** 构建记录 + 日志：只保留日志列表；成功的记录可直接“部署”，失败的记录可“重试”。 */
export function BuildsPanel({ jobs, busy, onDeploy, onRetry, onCancel, readLog, canManage = true }: {
  jobs: BuildJob[];
  busy: boolean;
  onDeploy: (job: BuildJob) => void;
  onRetry?: (job: BuildJob) => void;
  onCancel?: (job: BuildJob) => void;
  canManage?: boolean;
  /** Reads the log lines after `offset`, so the popup can be tailed. */
  readLog: (jobId: string, offset: number, cursor?: ByteLogCursor, signal?: AbortSignal) => Promise<LogSlice>;
}) {
  // One dialog for the whole list: the log lives in a fixed-size popup, so an
  // opened log never pushes the record cards around.
  const [logJob, setLogJob] = useState<BuildJob>();
  const [logLines, setLogLines] = useState<string[]>([]);
  const [logBusy, setLogBusy] = useState(false);
  const [logError, setLogError] = useState<string>();
  const offsetRef = useRef(0);
  const cursorRef = useRef<ByteLogCursor | undefined>(undefined);
  // Latest reader, so the polling effect below does not restart whenever the
  // parent re-creates its callback.
  const readLogRef = useRef(readLog);
  readLogRef.current = readLog;

  // Follow the record the popup is showing from the list the page keeps
  // refreshing, so the phase pill and footer keep up with the run.
  const liveJob = (logJob && jobs.find((job) => job.id === logJob.id)) ?? logJob;
  const running = Boolean(liveJob && !TERMINAL_BUILD_PHASES.has(liveJob.phase));

  const openLog = (job: BuildJob) => {
    offsetRef.current = 0;
    cursorRef.current = undefined;
    setLogJob(job);
    setLogLines([]);
    setLogBusy(true);
    setLogError(undefined);
  };

  /**
   * Tail the log while the record runs, then read once more after it settles.
   *
   * This used to be a single read at open time, so a build watched from the
   * start showed “暂无日志输出。” forever: the pane never picked up the output
   * the build was already writing.
   */
  useEffect(() => {
    if (!logJob) return;
    const jobId = logJob.id;
    let cancelled = false;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;

    const read = async (): Promise<boolean> => {
      try {
        const progress = await readLogPages(offsetRef.current, (offset, cursor) => readLogRef.current(jobId, offset, cursor, controller.signal), (slice, cursor) => {
          offsetRef.current = cursor.offset;
          cursorRef.current = cursor.cursor;
          setLogLines((previous) => appendLogWindow(cursor.replaced ? [] : previous, slice.lines, slice.continued, slice.trimPreviousCR));
          setLogError(undefined);
        }, () => cancelled, { cursor: cursorRef.current });
        return progress.complete;
      } catch (reason) {
        if (cancelled) return true;
        setLogError(reason instanceof Error ? reason.message : String(reason));
        return false;
      } finally {
        if (!cancelled) setLogBusy(false);
      }
    };

    const tick = async (): Promise<void> => {
      const complete = await read();
      if (cancelled || (!running && complete)) return;
      timer = setTimeout(() => void tick(), LOG_POLL_MS);
    };

    void tick();
    return () => {
      cancelled = true;
      controller.abort();
      if (timer) clearTimeout(timer);
    };
  }, [logJob, running]);

  if (jobs.length === 0) {
    return <EmptyState icon={Hammer} title="还没有构建任务" text="前往仓库的“服务”页签选择要构建的 MCP。构建成功后，本页会保留构建记录并提供部署入口。" />;
  }

  return <div className="flex flex-col gap-3">
    {jobs.map((job) => (
      <section className="min-w-0 overflow-hidden rounded-card border border-border bg-surface shadow-card" key={job.id}>
        <header className="flex items-start justify-between gap-4 px-5 py-4 max-sm:flex-col max-sm:gap-2 max-sm:px-4">
          <div className="flex min-w-0 items-start gap-3">
            <span className={cx(statusPillClass(job.phase), "mt-0.5 flex-none")}>{PHASE_LABELS[job.phase] ?? job.phase}</span>
            <div className="flex min-w-0 flex-col gap-1 [&>h2]:truncate [&>h2]:text-sm [&>h2]:font-semibold [&>p]:m-0 [&>p]:truncate [&>p]:text-xs [&>p]:text-copy">
              <h2 title={job.mcpId}>{job.mcpId}</h2>
              <p className="font-mono" title={`构建 ${job.id} · ${job.commit || job.ref}`}>{job.commit ? job.commit.slice(0, 12) : job.ref || "—"} · {job.id}</p>
            </div>
          </div>
          <time dateTime={job.createdAt} className="flex-none whitespace-nowrap text-xs leading-[18px] text-muted">创建于 {new Date(job.createdAt).toLocaleString()}</time>
        </header>
        <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border-subtle bg-surface-subtle px-5 py-3 max-sm:px-4">
          <div className="min-w-0 flex-1 space-y-1 text-xs text-copy">
            {job.imageRepository && <p className="truncate font-mono" title={`${job.imageRepository}:${job.tag || "—"}`}>{job.imageRepository}:{job.tag || "—"}</p>}
            <div className="flex flex-wrap gap-x-4 gap-y-1 text-muted">
            {job.pipIndexSource && <span>PyPI 来源：{job.pipIndexSource === "selection" ? "本次选择" : job.pipIndexSource === "project" ? "项目配置" : "默认"}</span>}
            {job.finishedAt && <span>结束于 {new Date(job.finishedAt).toLocaleString()}</span>}
            </div>
          </div>
          <div className="repo-actions ml-auto flex-wrap justify-end">
            {canManage && buildActions(job).cancel?.allowed && onCancel && <button className="secondary-button compact" onClick={() => onCancel(job)} disabled={busy} title="停止本次构建，等待执行器退出后可以重试"><Square size={15} />取消构建</button>}
            {canManage && buildActions(job).deploy.allowed && <button className="secondary-button compact" onClick={() => onDeploy(job)} disabled={busy} title={`部署 ${job.imageRepository}:${job.tag}`}><Rocket size={15} />部署</button>}
            {canManage && buildActions(job).retry.allowed && onRetry && <button className="secondary-button compact" onClick={() => onRetry(job)} disabled={busy} title="从失败处重试：复用 BuildKit 缓存（推送失败时镜像不会全量重建），可实时看日志"><RefreshCw size={15} />重试</button>}
            <button className="secondary-button compact" onClick={() => openLog(job)} title="查看该次构建的输出"><ScrollText size={15} />查看日志</button>
          </div>
        </div>
        {job.checks && job.checks.length > 0 && <details className="border-t border-border-subtle px-5 py-2.5 text-xs max-sm:px-4" aria-label="构建校验">
          <summary className="cursor-pointer text-copy marker:text-muted">构建校验 · {job.checks.filter((check) => check.status === "passed").length} 项通过{job.checks.some((check) => check.status !== "passed") && <span className="ml-2 text-danger">存在失败项</span>}</summary>
          <dl className="mt-3 space-y-2">{job.checks.map((check) => <div key={check.id}>
            <dt className={check.status === "passed" ? "text-success" : "text-danger"}>{check.id === "source" ? "源码" : check.id === "configuration" ? "配置" : check.id === "image" ? "镜像" : check.id === "build" ? "构建" : check.id}：{check.status === "passed" ? "通过" : "失败"}</dt>
            {check.detail && <dd className="mt-1 break-all font-mono leading-5 text-muted">{check.detail}</dd>}
          </div>)}</dl>
        </details>}
        {job.error && <div className="border-t border-danger-border bg-danger-soft px-5 py-3 max-sm:px-4 [&>strong]:mb-1 [&>strong]:block [&>strong]:text-xs [&>strong]:font-medium [&>strong]:text-danger [&>pre]:m-0 [&>pre]:max-h-40 [&>pre]:overflow-auto [&>pre]:whitespace-pre-wrap [&>pre]:break-all [&>pre]:font-mono [&>pre]:text-xs [&>pre]:leading-5 [&>pre]:text-danger"><strong>构建失败</strong><pre>{job.error}</pre></div>}
      </section>
    ))}
    <LogDialog
      open={Boolean(logJob)}
      onClose={() => setLogJob(undefined)}
      kicker="构建日志"
      title={liveJob?.mcpId ?? ""}
      subtitle={liveJob ? `${liveJob.repoId} · ${liveJob.commit ? `commit ${liveJob.commit.slice(0, 12)}` : liveJob.ref || "—"}` : undefined}
      status={liveJob && <span className={statusPillClass(liveJob.phase)}>{PHASE_LABELS[liveJob.phase] ?? liveJob.phase}</span>}
      lines={logLines}
      busy={logBusy}
      placeholder={logError ? `读取构建日志失败：${logError}` : logBusy ? "读取日志…" : running ? "等待输出…" : "暂无日志输出。"}
      footer={`${logError ? `读取失败：${logError} · ` : ""}${LOG_WINDOW_NOTICE}${liveJob?.finishedAt ? ` · 结束于 ${new Date(liveJob.finishedAt).toLocaleString()}` : ""}`}
    />
  </div>;
}
