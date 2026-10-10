import type { ReactNode } from "react";

/** Small rounded status chip shared by the repository roster and publish dialog. */
export function StatePill({ tone, children }: { tone: "success" | "warning" | "danger" | "neutral"; children: ReactNode }) {
  const colors = tone === "success" ? "bg-success-soft text-success" : tone === "warning" ? "bg-warning-soft text-warning" : tone === "danger" ? "bg-danger-soft text-danger" : "bg-surface-muted text-muted";
  return <span className={`inline-flex min-h-6 items-center rounded-full px-2 text-[11px] font-medium ${colors}`}>{children}</span>;
}
