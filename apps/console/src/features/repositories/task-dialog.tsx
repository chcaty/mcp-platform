import { useEffect, useRef, useState } from "react";
import { Dialog, DialogBackdrop, DialogPanel, DialogTitle } from "@headlessui/react";
import { RefreshCw, X } from "lucide-react";
import { ApiError, apiErrorMessage } from "../../api";
import type { ApiClient, BuildJob, Deployment, Pipeline } from "../../model";
import { cx } from "../../components/common";
import { buildActions, deploymentActions, pipelineActions } from "./actions";
import { LOG_DIALOG_PANEL_CLASS } from "../../components/log-dialog";
import { type DeploymentWatch, isAcceptedDeploymentVersion } from "./deployment-watch";
import { appendLogWindow, logQuery, LOG_WINDOW_NOTICE, readLogPages, type ByteLogCursor, type LogSlice } from "./log-tailing";
import { PHASE_LABELS, PIPELINE_LABELS, STATE_LABELS, statusPillClass } from "./repository-status";

export type WatchTask = { kind: "build" | "pipeline"; id: string; title: string } | DeploymentWatch;
type DeploymentOutcome = { operationId: string } & ({ result: Deployment } | { error: unknown });

/** Which underlying log stream the dialog should tail right now. */
interface LogSource { kind: "build" | "deploy"; id: string }

const TERMINAL_BUILD_PHASES: ReadonlySet<string> = new Set(["done", "failed", "canceled"]);
const TERMINAL_PIPELINE_PHASES: ReadonlySet<string> = new Set(["done", "failed"]);
const TERMINAL_DEPLOYMENT_STATES: ReadonlySet<string> = new Set(["healthy", "error", "stopped"]);

function logSourceUrl(source: LogSource, offset: number, cursor?: ByteLogCursor): string {
  return source.kind === "build"
    ? `/api/builds/${encodeURIComponent(source.id)}/log?${logQuery(offset, cursor)}`
    : `/api/deployments/${encodeURIComponent(source.id)}/log?${logQuery(offset, cursor)}`;
}

/**
 * Which log stream should be tailed for the current pipeline state. A
 * one-click pipeline runs two stages with separate logs: the BuildKit build
 * log, then the deployment log of the instance (`deployId ?? mcpId`). Follow
 * the stage that actually ran so a failed pipeline never switches to — and
 * wipes the pane with — a stream that has no output for this run.
 */
function pipelineLogSource(pipeline: Pipeline): LogSource | undefined {
  if (pipeline.phase === "building") {
    return pipeline.buildId ? { kind: "build", id: pipeline.buildId } : undefined;
  }
  if (pipeline.phase === "deploying" || pipeline.phase === "done") {
    return { kind: "deploy", id: pipeline.deployId ?? pipeline.mcpId };
  }
  // "failed": the deployment log is only meaningful once the build finished
  // (a tag was produced / a deployment was recorded). When the failure came
  // from the build stage, keep the build log on screen — its tail carries
  // the docker output and the "[build] failed: …" reason — instead of
  // clearing it to fetch an empty deployment log.
  if (pipeline.deploymentId || pipeline.tag) {
    return { kind: "deploy", id: pipeline.deployId ?? pipeline.mcpId };
  }
  return pipeline.buildId ? { kind: "build", id: pipeline.buildId } : undefined;
}

/**
 * Modal that opens as soon as a build / deploy / one-click action is started and
 * prints the operation log live (incremental offset tailing) with a spinner.
 * Polling stops when the underlying record reaches a terminal state; the task
 * itself keeps running server-side if the dialog is closed early.
 */
export function TaskDialog({ api, task, onClose, onRetry }: {
  api: ApiClient;
  task: WatchTask;
  onClose: () => void;
  /** When provided and the task ended in failure, a “重试” button is shown. */
  onRetry?: () => void | Promise<void>;
}) {
  const [statusText, setStatusText] = useState<string>("排队中…");
  const [phaseState, setPhaseState] = useState<"ok" | "bad" | "run">("run");
  const [lines, setLines] = useState<string[]>([]);
  const [errorText, setErrorText] = useState<string>();
  const [retrying, setRetrying] = useState(false);
  const [retryAllowed, setRetryAllowed] = useState(false);
  const logRef = useRef<HTMLPreElement>(null);
  const offsetRef = useRef(0);
  const cursorRef = useRef<ByteLogCursor | undefined>(undefined);
  const sourceRef = useRef<string>("");
  const [deploymentOutcome, setDeploymentOutcome] = useState<DeploymentOutcome>();
  const operation = task.kind === "deploy" ? task.operation : undefined;
  const outcome = deploymentOutcome?.operationId === operation?.id ? deploymentOutcome : undefined;

  useEffect(() => {
    if (!operation) return;
    let active = true;
    void operation.completion.then(
      (result) => { if (active) setDeploymentOutcome({ operationId: operation.id, result }); },
      (error: unknown) => { if (active) setDeploymentOutcome({ operationId: operation.id, error }); },
    );
    return () => { active = false; };
  }, [operation]);

  useEffect(() => {
    sourceRef.current = "";
    offsetRef.current = 0;
    cursorRef.current = undefined;
    setLines([]);
    setStatusText("排队中…");
    setPhaseState("run");
    setErrorText(undefined);
    setRetryAllowed(false);
  }, [task.kind, task.id, operation?.id]);

  // Keep the log pane pinned to the newest output while streaming.
  useEffect(() => {
    const pane = logRef.current;
    if (pane) pane.scrollTop = pane.scrollHeight;
  }, [lines]);

  useEffect(() => {
    let cancelled = false;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    let acceptedObserved = false;

    const resetSource = (key: string) => {
      if (sourceRef.current !== key) {
        sourceRef.current = key;
        offsetRef.current = 0;
        cursorRef.current = undefined;
        setLines([]);
      }
    };

    const appendSource = async (source: LogSource): Promise<boolean> => {
      resetSource(`${source.kind}:${source.id}`);
      const progress = await readLogPages(offsetRef.current, async (offset, cursor) => {
        return api<LogSlice>(logSourceUrl(source, offset, cursor), { signal: controller.signal });
      }, (slice, cursor) => {
        offsetRef.current = cursor.offset;
        cursorRef.current = cursor.cursor;
        setLines((previous) => appendLogWindow(cursor.replaced ? [] : previous, slice.lines, slice.continued, slice.trimPreviousCR));
      }, () => cancelled, { cursor: cursorRef.current });
      return progress.complete;
    };

    const tick = async (): Promise<void> => {
      if (cancelled) return;
      let terminal = false;
      let logsComplete = true;
      try {
        if (task.kind === "build") {
          const job = await api<BuildJob>(`/api/builds/${encodeURIComponent(task.id)}`, { signal: controller.signal });
          if (cancelled) return;
          setStatusText(PHASE_LABELS[job.phase] ?? job.phase);
          setErrorText(job.error);
          setRetryAllowed(buildActions(job).retry.allowed);
          setPhaseState(job.phase === "done" ? "ok" : TERMINAL_BUILD_PHASES.has(job.phase) ? "bad" : "run");
          terminal = TERMINAL_BUILD_PHASES.has(job.phase);
          logsComplete = await appendSource({ kind: "build", id: job.id });
        } else if (task.kind === "deploy") {
          if (outcome && "error" in outcome) {
            setStatusText("请求失败");
            setPhaseState("bad");
            setErrorText(apiErrorMessage(outcome.error));
            setRetryAllowed(false);
            return;
          }
          const accepted = outcome && "result" in outcome ? outcome.result : undefined;
          let deployment: Deployment | undefined;
          if (accepted && (!acceptedObserved || TERMINAL_DEPLOYMENT_STATES.has(accepted.state))) {
            // A synchronous POST's own result is authoritative. Never let a
            // delayed GET of the previous run replace it.
            deployment = accepted;
            acceptedObserved = true;
          } else {
            try {
              deployment = await api<Deployment>(`/api/deployments/${encodeURIComponent(task.id)}`, { signal: controller.signal });
            } catch (reason) {
              if (!(reason instanceof ApiError && reason.status === 404 && !accepted)) throw reason;
            }
          }
          if (cancelled) return;
          if (accepted && deployment && !isAcceptedDeploymentVersion(deployment, accepted)) deployment = undefined;
          const current = deployment && (accepted || !TERMINAL_DEPLOYMENT_STATES.has(deployment.state));
          if (current && deployment) {
            setStatusText(STATE_LABELS[deployment.state] ?? deployment.state);
            setErrorText(deployment.error);
            setRetryAllowed(deploymentActions(deployment).retry.allowed);
            terminal = Boolean(accepted && TERMINAL_DEPLOYMENT_STATES.has(deployment.state));
            setPhaseState(terminal ? deployment.state === "healthy" ? "ok" : "bad" : "run");
            logsComplete = await appendSource({ kind: "deploy", id: deployment.id });
          } else {
            // healthy/error/stopped may belong to the previous deployment
            // while this request is still syncing Git. Keep waiting for POST.
            setStatusText(accepted ? "等待本次部署状态…" : "部署请求处理中…");
            setPhaseState("run");
            setErrorText(undefined);
          }
        } else {
          const pipeline = await api<Pipeline>(`/api/pipelines/${encodeURIComponent(task.id)}`, { signal: controller.signal });
          if (cancelled) return;
          setStatusText(PIPELINE_LABELS[pipeline.phase] ?? pipeline.phase);
          setErrorText(pipeline.error);
          setRetryAllowed(pipelineActions(pipeline).retry.allowed);
          setPhaseState(pipeline.phase === "done" ? "ok" : TERMINAL_PIPELINE_PHASES.has(pipeline.phase) ? "bad" : "run");
          terminal = TERMINAL_PIPELINE_PHASES.has(pipeline.phase);
          const source = pipelineLogSource(pipeline);
          if (source) logsComplete = await appendSource(source);
        }
      } catch (reason) {
        if (cancelled) return;
        setErrorText(apiErrorMessage(reason));
        // A failed log read must not be mistaken for a fully drained log.
        logsComplete = false;
        if (reason instanceof ApiError && [401, 403].includes(reason.status)) return;
      }
      if (cancelled || (terminal && logsComplete)) return;
      timer = setTimeout(() => void tick(), 1_200);
    };

    void tick();
    return () => {
      cancelled = true;
      controller.abort();
      if (timer) clearTimeout(timer);
    };
  }, [task.kind, task.id, operation?.id, outcome, api]);

  const running = phaseState === "run";
  const failed = !running && phaseState === "bad";
  // If a run finished without any streamed log lines, put the failure reason
  // into the log pane itself (instead of only in the truncated footer) so it
  // stays readable and scrollable.
  const logContent = lines.length
    ? lines.join("\n")
    : running
      ? "等待日志输出…"
      : errorText || "（本次执行没有产生日志）";
  const retry = async () => {
    if (!onRetry || retrying) return;
    setRetrying(true);
    try {
      await onRetry();
    } finally {
      setRetrying(false);
    }
  };
  return <Dialog open onClose={onClose} className="relative z-[var(--ui-z-modal)]">
    <DialogBackdrop className="fixed inset-0 bg-[var(--ui-overlay)] backdrop-blur-[1px]" />
    <div className="fixed inset-0 grid place-items-center p-5 max-sm:p-3">
    <DialogPanel className={cx("flex flex-col overflow-hidden rounded-overlay border border-border-subtle bg-[var(--ui-surface-overlay)] shadow-overlay", LOG_DIALOG_PANEL_CLASS)}>
      <div className="flex items-start gap-3 border-b border-border-subtle px-5 py-3.5 max-sm:p-3">
        <span className={cx("grid size-8 flex-none place-items-center rounded-ui bg-surface-muted text-copy", phaseState === "run" && "text-warning [&>svg]:animate-spin")}><RefreshCw size={16} /></span>
        <div className="flex min-w-0 flex-1 flex-col gap-1 [&>p]:m-0 [&>p]:text-xs [&>p]:leading-[18px] [&>p]:text-copy">
          <div className="flex items-center gap-2 [&>h2]:truncate [&>h2]:text-[15px] [&>h2]:font-semibold"><DialogTitle as="h2">{task.title}</DialogTitle><span className={statusPillClass(phaseState === "ok" ? "done" : phaseState === "bad" ? "failed" : "building")}>{statusText}</span></div>
          {running && <p>正在执行，实时输出日志；关闭弹窗不会中断任务。</p>}
          {!running && <p>{task.kind === "deploy" ? "本次部署已结束" : "本次任务已结束"}</p>}
        </div>
        <button className="icon-button compact" onClick={onClose} aria-label="关闭任务日志" title="关闭（任务继续在后台运行）"><X size={16} /></button>
      </div>
      <pre ref={logRef} data-testid="task-log-pane" className="m-0 min-h-[200px] flex-1 overflow-auto whitespace-pre-wrap break-all border-0 bg-surface-muted px-4 py-3 font-mono text-xs leading-5 text-ink [tab-size:2] max-sm:min-h-40">{logContent}</pre>
      <div className="flex flex-wrap items-center gap-3 border-t border-border-subtle bg-surface-subtle px-5 py-2.5 max-sm:p-3">
        <span className="flex-none text-xs text-muted" title={LOG_WINDOW_NOTICE}>{running ? "任务进行中…" : phaseState === "ok" ? "✓ 已完成" : "✗ 执行失败"}</span>
        <span className="text-xs text-muted">{LOG_WINDOW_NOTICE}</span>
        {errorText && <span className="min-w-0 flex-1 truncate font-mono text-xs text-danger hover:whitespace-normal hover:break-all">{errorText}</span>}
        {failed && retryAllowed && onRetry && (
          <button className="secondary-button" onClick={() => void retry()} disabled={retrying} title="从失败的地方继续：已推好的镜像不会重新构建，部署中会保留已运行的同镜像容器只续等健康检查">
            <RefreshCw size={15} />{retrying ? "重试中…" : "重试"}
          </button>
        )}
        <button className="secondary-button" onClick={onClose}>{running ? "后台运行并关闭" : "关闭"}</button>
      </div>
    </DialogPanel>
    </div>
  </Dialog>;
}

