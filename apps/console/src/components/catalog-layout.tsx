import type { ReactNode } from "react";
import { ArrowLeft, RefreshCw } from "lucide-react";
import { Button } from "./button";
import { PageBody } from "./page-shell";
import { PageIntro } from "./page-intro";

type Heading = {
  title: ReactNode;
  description?: ReactNode;
  refreshing?: boolean;
  onRefresh?: () => void;
};

export function CatalogListLayout({ title, description, refreshing, onRefresh, toolbar, notices, children }: Heading & {
  toolbar: ReactNode; notices?: ReactNode; children: ReactNode;
}) {
  return <PageBody>
    <PageIntro className="mb-4 flex-none" title={title} description={description}
      actions={onRefresh && <Button disabled={refreshing} onClick={onRefresh}><RefreshCw aria-hidden="true" size={15} className={refreshing ? "motion-safe:animate-spin" : undefined} />刷新目录</Button>} />
    <div className="mb-4 flex flex-none flex-wrap items-center gap-2">{toolbar}</div>
    {notices}
    <div className="min-h-0 flex-1 pb-4 lg:overflow-y-auto lg:overscroll-contain lg:pr-1" aria-busy={refreshing}>{children}</div>
  </PageBody>;
}

export function CatalogDetailLayout({ title, description, refreshing, onRefresh, actions, backLabel, onBack, children }: Heading & {
  actions?: ReactNode; backLabel: string; onBack: () => void; children: ReactNode;
}) {
  return <PageBody>
    <PageIntro compact className="mb-3 flex-none" title={title} description={description}
      leading={<Button size="sm" iconOnly onClick={onBack} aria-label={backLabel} title={backLabel}><ArrowLeft aria-hidden="true" size={16} /><span className="sr-only">{backLabel}</span></Button>}
      actions={<>{onRefresh && <Button size="sm" disabled={refreshing} onClick={onRefresh}><RefreshCw aria-hidden="true" size={15} className={refreshing ? "motion-safe:animate-spin" : undefined} />刷新资料</Button>}{actions}</>} />
    <div className="min-h-0 flex-1 space-y-5 pb-4 lg:overflow-y-auto lg:overscroll-contain lg:pr-1">{children}</div>
  </PageBody>;
}
