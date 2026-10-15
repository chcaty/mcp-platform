import { Menu } from "lucide-react";
import type { ReactNode } from "react";
import type { ServerSnapshot } from "../model";
import { StatusBadge } from "./common";

export function PageHeader({
  title,
  status,
  actions,
  onOpenNavigation,
}: {
  title: string;
  status?: ServerSnapshot["status"];
  actions?: ReactNode;
  onOpenNavigation: () => void;
}) {
  return <header className="sticky top-0 z-[var(--ui-z-sticky)] flex h-[var(--topbar-h)] items-center gap-3 border-b border-border-subtle bg-canvas px-[var(--ui-page-gutter)] max-sm:px-4">
    <button className="icon-button flex-none lg:!hidden" onClick={onOpenNavigation} aria-label="打开主导航"><Menu aria-hidden="true" size={19} /></button>
    <div className="flex min-w-0 flex-1 items-center gap-2.5">
      <h1 className="min-w-0 truncate text-[15px] font-semibold leading-5 text-ink" title={title}>{title}</h1>
      {status && <span className="flex-none max-sm:hidden"><StatusBadge status={status} /></span>}
    </div>
    {actions && <div className="flex flex-none items-center gap-2">{actions}</div>}
  </header>;
}
