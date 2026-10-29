import { useState } from "react";
import { Dialog, DialogBackdrop, DialogPanel, DialogTitle } from "@headlessui/react";
import { Check, RefreshCw, Square, X, XCircle } from "lucide-react";
import type { ApiClient } from "../../model";
import { cx } from "../../components/common";
import { LOG_DIALOG_PANEL_CLASS } from "../../components/log-dialog";
import { LogPane } from "../../components/log-pane";
import { LOG_WINDOW_NOTICE } from "./log-tailing";
import { statusPillClass } from "./repository-status";
import { useTaskProgress, type WatchTask } from "./use-task-progress";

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
  const logContent = lines.length ? lines.join("\n") : running ? "等待日志输出…" : errorText || (phaseState === "canceled" ? "本次任务已取消。" : "（本次执行没有产生日志）");
  const retry = async () => {
    if (!onRetry || retrying) return;
    setRetrying(true);
    try { await onRetry(); }
    finally { setRetrying(false); }
  };
  return <Dialog open onClose={onClose} className="relative z-[var(--ui-z-modal)]">
    <DialogBackdrop className="fixed inset-0 bg-[var(--ui-overlay)] backdrop-blur-[1px]" />
    <div className="fixed inset-0 grid place-items-center p-5 max-sm:p-3">
    <DialogPanel className={cx("flex flex-col overflow-hidden rounded-overlay border border-border-subtle bg-[var(--ui-surface-overlay)] shadow-overlay", LOG_DIALOG_PANEL_CLASS)}>
      <div className="flex flex-none items-start gap-3 border-b border-border-subtle px-5 py-3.5 max-sm:p-3">
        <span aria-hidden="true" className={cx("grid size-8 flex-none place-items-center rounded-ui bg-surface-muted text-copy", running && "text-warning [&>svg]:animate-spin", phaseState === "ok" && "text-success", phaseState === "bad" && "text-danger")}>{running ? <RefreshCw size={16} /> : phaseState === "ok" ? <Check size={16} /> : phaseState === "canceled" ? <Square size={16} /> : <XCircle size={16} />}</span>
        <div className="flex min-w-0 flex-1 flex-col gap-1 [&>p]:m-0 [&>p]:text-xs [&>p]:leading-[18px] [&>p]:text-copy">
          <div className="flex flex-wrap items-center gap-2 [&>h2]:min-w-0 [&>h2]:truncate [&>h2]:text-[15px] [&>h2]:font-semibold"><DialogTitle as="h2">{task.title}</DialogTitle><span className={statusPillClass(phase)}>{statusText}</span></div>
          {running && <p>{phase === "canceling" ? "正在停止任务，结束后可重试；关闭弹窗不会撤销取消请求。" : "正在执行，实时输出日志；关闭弹窗不会中断任务。"}</p>}
          {!running && <p>{phaseState === "bad" ? "执行失败，请查看日志与错误详情。" : phaseState === "canceled" ? "任务已取消，已有日志仍可查看。" : task.kind === "deploy" ? "本次部署已完成" : "本次任务已完成"}</p>}
        </div>
        <button className="icon-button compact" onClick={onClose} aria-label="关闭任务日志" title="关闭（任务继续在后台运行）"><X size={16} /></button>
      </div>
      <LogPane testId="task-log-pane" text={logContent} className="m-0 min-h-0 flex-1 overflow-auto border-0 bg-surface-muted px-4 py-3 font-mono text-xs leading-5 text-ink [tab-size:2]" />
      {errorText && <div role="alert" className="max-h-16 flex-none overflow-auto border-t border-danger-border bg-danger-soft px-4 py-2 font-mono text-xs leading-5 text-danger break-all">{errorText}</div>}
      <footer className="flex flex-none flex-col gap-2 border-t border-border-subtle bg-surface-subtle px-5 py-2.5 max-sm:p-3">
        <p className="text-xs leading-5 text-muted">{LOG_WINDOW_NOTICE}</p>
        <div className="flex flex-wrap items-center justify-end gap-2">
          {canManage && (cancelAllowed || cancelingRequest) && <button className="secondary-button" onClick={() => void cancelTask()} disabled={cancelingRequest} title="请求服务端停止本次任务；进入部署阶段的流水线需要使用回滚或移除。">
            <Square size={15} />{cancelingRequest ? "请求取消…" : phase === "canceling" ? "重试取消" : "取消任务"}
          </button>}
          {canManage && failed && retryAllowed && onRetry && (
            <button className="secondary-button" onClick={() => void retry()} disabled={retrying} title="重新执行任务，复用已有缓存；镜像已构建完成的流水线会从部署阶段继续。">
              <RefreshCw size={15} />{retrying ? "重试中…" : "重试"}
            </button>
          )}
          <button className="secondary-button" onClick={onClose}>{running && phase !== "canceling" ? "后台运行并关闭" : "关闭"}</button>
        </div>
      </footer>
    </DialogPanel>
    </div>
  </Dialog>;
}
