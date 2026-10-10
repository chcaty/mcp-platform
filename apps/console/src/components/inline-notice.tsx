import { useEffect, type ReactNode } from "react";
import { AlertTriangle, CheckCircle2, Info, XCircle, X } from "lucide-react";
import { cx } from "./common";

export type NoticeTone = "info" | "success" | "warning" | "danger";

const toneClass: Record<NoticeTone, string> = {
  info: "border-border bg-surface-muted text-copy",
  success: "border-success-border bg-success-soft text-success",
  warning: "border-warning-border bg-warning-soft text-warning",
  danger: "border-danger-border bg-danger-soft text-danger",
};

const toneIcon = {
  info: Info,
  success: CheckCircle2,
  warning: AlertTriangle,
  danger: XCircle,
};

export function InlineNotice({ tone = "info", children, onDismiss, autoDismissMs, className }: {
  tone?: NoticeTone;
  children: ReactNode;
  onDismiss?: () => void;
  autoDismissMs?: number;
  className?: string;
}) {
  useEffect(() => {
    if (!onDismiss || !autoDismissMs) return;
    const timer = window.setTimeout(onDismiss, autoDismissMs);
    return () => window.clearTimeout(timer);
  }, [autoDismissMs, onDismiss]);

  const Icon = toneIcon[tone];
  return <div
    className={cx("flex items-start gap-3 rounded-control border px-4 py-3 text-[13px] leading-5", toneClass[tone], className)}
    role={tone === "danger" ? "alert" : "status"}
    aria-live={tone === "danger" ? "assertive" : "polite"}
  >
    <Icon aria-hidden="true" className="mt-0.5 flex-none" size={16} />
    <div className="min-w-0 flex-1">{children}</div>
    {onDismiss && <button type="button" className="-mr-1 grid size-6 flex-none place-items-center rounded-ui text-current opacity-70 hover:bg-black/5 hover:opacity-100" onClick={onDismiss} aria-label="关闭通知"><X aria-hidden="true" size={14} /></button>}
  </div>;
}
