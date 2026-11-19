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
    <div className="mb-4 flex-none"><Button size="sm" onClick={onBack}><ArrowLeft aria-hidden="true" size={14} />{backLabel}</Button></div>
    <PageIntro className="mb-5 flex-none" title={title} description={description}
      actions={<>{onRefresh && <Button disabled={refreshing} onClick={onRefresh}><RefreshCw aria-hidden="true" size={15} className={refreshing ? "motion-safe:animate-spin" : undefined} />刷新资料</Button>}{actions}</>} />
    <div className="min-h-0 flex-1 space-y-5 pb-4 lg:overflow-y-auto lg:overscroll-contain lg:pr-1">{children}</div>
  </PageBody>;
}
