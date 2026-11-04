import type { ReactNode } from "react";
import { cx } from "../lib/classnames";

export type StatePillTone = "success" | "warning" | "danger" | "neutral";

/** Shared status colors; callers retain their domain's labels and sizing. */
export function StatePill({ tone, children, className = "min-h-6 px-2 text-[11px]" }: {
  tone: StatePillTone;
  children: ReactNode;
  className?: string;
}) {
  const colors = tone === "success" ? "bg-success-soft text-success" : tone === "warning" ? "bg-warning-soft text-warning" : tone === "danger" ? "bg-danger-soft text-danger" : "bg-surface-muted text-muted";
  return <span className={cx("inline-flex items-center rounded-full font-medium", colors, className)}>{children}</span>;
}
