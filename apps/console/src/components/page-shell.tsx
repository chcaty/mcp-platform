import type { ReactNode } from "react";
import type { ServerSnapshot } from "../model";
import { cx } from "../lib/classnames";
import { PageHeader } from "./page-header";

export type PageKind = "hub" | "detail" | "workspace";

/** Shared Console frame: navigation lives outside, while title, width and scrolling stay consistent. */
export function PageShell({ kind, title, status, actions, onOpenNavigation, children }: {
  kind: PageKind;
  title: string;
  status?: ServerSnapshot["status"];
  actions?: ReactNode;
  onOpenNavigation: () => void;
  children: ReactNode;
}) {
  return <>
    <PageHeader kind={kind} title={title} status={status} actions={actions} onOpenNavigation={onOpenNavigation} />
    <div id="main-content" tabIndex={-1} data-page-kind={kind} className="m-0 mx-auto w-full max-w-[var(--ui-content-max)] scroll-mt-[var(--topbar-h)] p-[var(--ui-page-gutter)] outline-none max-sm:p-4 lg:flex lg:h-[calc(100vh-var(--topbar-h))] lg:flex-col lg:overflow-hidden">{children}</div>
  </>;
}

/** Content below a page title, toolbar or status area. Each page owns its data, not its dimensions. */
export function PageBody({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cx("flex min-h-0 min-w-0 w-full flex-1 flex-col", className)}>{children}</div>;
}
