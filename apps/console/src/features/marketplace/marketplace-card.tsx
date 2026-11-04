import { ArrowRight } from "lucide-react";
import type { ServiceTab } from "../../app/navigation/console-location";
import { Button } from "../../components/button";
import type { MarketEntry } from "../../model";
import { marketSourceSummary, marketStatusLabel, marketStatusTone, primaryUsageAction } from "./model";

export function MarketplaceCard({ entry, onSelect, onOpenService }: {
  entry: MarketEntry;
  onSelect: (id: string) => void;
  onOpenService: (id: string, tab?: ServiceTab) => void;
}) {
  const source = marketSourceSummary(entry);
  const usage = primaryUsageAction(entry);
  const capabilities = entry.capabilities;
  const counts = [
    ["应用", capabilities.apps ?? 0],
    ["工具", capabilities.playgroundTools ?? capabilities.tools],
    ["资源", capabilities.resources],
    ["提示词", capabilities.prompts],
  ] as const;
  const visibleCounts = counts.filter(([, count]) => count > 0);

  return <article className="panel flex h-full min-w-0 flex-col gap-4">
    <header className="min-w-0">
      <div className="mb-2 flex min-w-0 items-center justify-between gap-3 text-xs text-muted">
        <span className="truncate" title={source}>{source}</span>
        <span className="inline-flex flex-none items-center gap-1.5 text-copy"><span aria-hidden="true" className={`size-1.5 rounded-full ${marketStatusTone(entry)}`} />{marketStatusLabel(entry)}</span>
      </div>
      <h2 className="break-words text-base font-semibold leading-6 text-ink">{entry.displayName}</h2>
      <p className="mt-1 truncate font-mono text-xs text-muted" title={entry.mcpId}>{entry.mcpId}</p>
    </header>
    <p className={`line-clamp-2 min-h-10 break-words text-[13px] leading-5 ${entry.metadata?.description ? "text-copy" : "text-muted"}`}>{entry.metadata?.description || "暂无用途说明"}</p>
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-xs text-copy" aria-label="MCP 能力概览">
      {capabilities.known && visibleCounts.length > 0 ? visibleCounts.map(([label, count]) => <span key={label}><strong className="mr-1 font-semibold tabular-nums text-ink">{count}</strong>{label}</span>) : <span className="text-muted">{capabilities.known ? "暂无已发现的能力" : "尚无能力快照"}</span>}
      {entry.deploymentCount > 0 && <span className="text-muted">{entry.deploymentCount} 个部署实例</span>}
    </div>
    {Boolean(entry.metadata?.categories?.length || entry.metadata?.tags?.length) && <div className="flex flex-wrap gap-2 text-xs">
      {entry.metadata?.categories?.slice(0, 2).map((category) => <span key={`category:${category}`} className="max-w-full truncate rounded bg-accent-soft px-2 py-0.5 text-accent" title={category}>{category}</span>)}
      {entry.metadata?.tags?.slice(0, 3).map((tag) => <span key={`tag:${tag}`} className="max-w-full truncate py-0.5 text-muted" title={tag}>#{tag}</span>)}
    </div>}
    <footer className="mt-auto flex flex-wrap items-center justify-between gap-3 border-t border-border-subtle pt-4">
      <Button variant="text" size="sm" onClick={() => onSelect(entry.id)}>查看详情<ArrowRight aria-hidden="true" size={14} /></Button>
      {usage && <Button size="sm" variant="primary" onClick={() => onOpenService(usage.service.id, usage.action.tab)}>{usage.action.label}</Button>}
    </footer>
  </article>;
}
