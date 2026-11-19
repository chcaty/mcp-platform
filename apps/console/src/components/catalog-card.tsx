import type { ReactNode } from "react";
import { ArrowRight } from "lucide-react";
import { Button } from "./button";

/** Shared presentation for capability summaries; each feature owns its actions and metadata. */
export function CatalogCard({ source, title, identifier, description, status, children, action, onSelect }: {
  source: string; title: string; identifier: string; description?: string;
  status?: ReactNode; children?: ReactNode; action?: ReactNode; onSelect: () => void;
}) {
  return <article className="panel flex h-full min-w-0 flex-col gap-4">
    <header className="min-w-0">
      <div className="flex min-w-0 items-start justify-between gap-3">
        <h2 className="min-w-0 flex-1 break-words text-base font-semibold leading-6 text-ink">{title}</h2>
        {status && <div className="flex-none pt-1 text-xs">{status}</div>}
      </div>
      <div className="mt-1 flex min-w-0 items-center gap-3 text-muted">
        <p className="min-w-0 flex-1 truncate font-mono text-xs" title={identifier}>{identifier}</p>
        <span className="max-w-[45%] truncate text-[11px]" title={source}>{source}</span>
      </div>
    </header>
    <p className={`line-clamp-2 min-h-10 break-words text-[13px] leading-5 ${description ? "text-copy" : "text-muted"}`}>{description || "暂无用途说明"}</p>
    {children}
    <footer className="mt-auto flex min-h-12 flex-wrap items-center justify-between gap-3 border-t border-border-subtle pt-4">
      <Button variant="text" size="sm" onClick={onSelect}>查看详情<ArrowRight aria-hidden="true" size={14} /></Button>{action}
    </footer>
  </article>;
}
