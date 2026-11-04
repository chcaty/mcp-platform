import { Menu } from "lucide-react";
import type { ReactNode } from "react";
import type { ServerSnapshot } from "../model";
import type { PageKind } from "./page-shell";
import { Button } from "./button";

export function PageHeader({
  title,
  status,
  actions,
  kind,
  onOpenNavigation,
}: {
  title: string;
  status?: ServerSnapshot["status"];
  actions?: ReactNode;
  kind: PageKind;
  onOpenNavigation: () => void;
}) {
  const statusLabels = { connected: "已连接", error: "异常", disabled: "已停用" };
  const statusDot = status === "connected" ? "bg-success" : status === "error" ? "bg-danger" : "bg-disabled";
  return <header className="sticky top-0 z-[var(--ui-z-sticky)] h-[var(--topbar-h)] border-b border-border-subtle bg-surface">
    <div data-page-kind={kind} className="flex h-full w-full items-center gap-3 px-[var(--ui-page-gutter)] max-sm:px-4">
      <Button variant="icon" className="flex-none lg:!hidden" onClick={onOpenNavigation} aria-label="打开主导航"><Menu aria-hidden="true" size={19} /></Button>
      <div className="flex min-w-0 flex-1 items-center gap-2.5">
        <h1 className="min-w-0 truncate text-base font-semibold leading-6 tracking-[-0.01em] text-ink" title={title}>{title}</h1>
        {status && <span className="status-badge flex-none max-sm:hidden" data-status={status}><span aria-hidden="true" className={`size-1.5 flex-none rounded-full ${statusDot}`} />{statusLabels[status]}</span>}
      </div>
      {actions && <div className="flex flex-none items-center gap-2">{actions}</div>}
    </div>
  </header>;
}
