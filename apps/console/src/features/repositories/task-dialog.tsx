import { useState } from "react";
import { Check, RefreshCw, Square, XCircle } from "lucide-react";
import type { ApiClient } from "../../model";
import { cx } from "../../lib/classnames";
import { LogDialog } from "../../components/log-dialog";
import { InlineNotice } from "../../components/inline-notice";
import { LOG_WINDOW_NOTICE } from "./log-tailing";
import { statusTone } from "./repository-status";
import { StatePill } from "../../components/state-pill";
import { useTaskProgress, type WatchTask } from "./use-task-progress";
import { Button } from "../../components/button";

export type { WatchTask } from "./use-task-progress";

/** A task's presentation. Reads and explicit cancellation belong to the hook;
 * closing this dialog leaves the server-side task running. */
export function TaskDialog({ api, task, onClose, onRetry, canManage = true }: {
  api: ApiClient;
  task: WatchTask;
  onClose: () => void;
  onRetry?: () => void | Promise<void>;
  canManage?: boolean;
}) {
  const { phase, statusText, phaseState, lines, errorText, retryAllowed, cancelAllowed, cancelingRequest, cancelTask } = useTaskProgress(api, task);
  const [retrying, setRetrying] = useState(false);
  const running = phaseState === "run";
  const failed = phaseState === "bad" || phaseState === "canceled";
  const placeholder = running ? "等待日志输出…" : errorText || (phaseState === "canceled" ? "本次任务已取消。" : "（本次执行没有产生日志）");
  const description = running
    ? phase === "canceling" ? "正在停止任务，结束后可重试；关闭弹窗不会撤销取消请求。" : "正在执行，实时输出日志；关闭弹窗不会中断任务。"
    : phaseState === "bad" ? "执行失败，请查看日志与错误详情。" : phaseState === "canceled" ? "任务已取消，已有日志仍可查看。" : task.kind === "deploy" ? "本次部署已完成" : "本次任务已完成";
  const retry = async () => {
    if (!onRetry || retrying) return;
    setRetrying(true);
    try { await onRetry(); }
    finally { setRetrying(false); }
  };
  return <LogDialog open onClose={onClose} kicker="任务日志" title={task.title} description={description}
    leading={<span aria-hidden="true" className={cx("grid size-8 flex-none place-items-center rounded-ui bg-surface-muted text-copy", running && "text-warning [&>svg]:animate-spin", phaseState === "ok" && "text-success", phaseState === "bad" && "text-danger")}>{running ? <RefreshCw size={16} /> : phaseState === "ok" ? <Check size={16} /> : phaseState === "canceled" ? <Square size={16} /> : <XCircle size={16} />}</span>}
    status={<StatePill tone={statusTone(phase)} className="self-start px-2 text-xs">{statusText}</StatePill>}
    lines={lines} placeholder={placeholder} paneTestId="task-log-pane" footer={LOG_WINDOW_NOTICE}
    notice={errorText && <InlineNotice tone="danger" className="max-h-16 flex-none overflow-auto break-all rounded-none border-x-0 border-b-0 py-2 font-mono text-xs">{errorText}</InlineNotice>}
    closeText={running && phase !== "canceling" ? "后台运行并关闭" : "关闭"}
    controls={<>
      {canManage && (cancelAllowed || cancelingRequest) && <Button onClick={() => void cancelTask()} disabled={cancelingRequest} title="请求服务端停止本次任务；进入部署阶段的流水线需要使用回滚或移除。">
        <Square size={15} />{cancelingRequest ? "请求取消…" : phase === "canceling" ? "重试取消" : "取消任务"}
      </Button>}
      {canManage && failed && retryAllowed && onRetry && <Button onClick={() => void retry()} disabled={retrying} title="重新执行任务，复用已有缓存；镜像已构建完成的流水线会从部署阶段继续。">
        <RefreshCw size={15} />{retrying ? "重试中…" : "重试"}
      </Button>}
    </>} />;
}
