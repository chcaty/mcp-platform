import { CatalogCard } from "../../components/catalog-card";
import type { ServiceTab } from "../../app/navigation/console-location";
import { Button } from "../../components/button";
import type { MarketEntry } from "../../model";
import { marketSourceSummary, marketStatusLabel, marketStatusTone, primaryUsageAction } from "./model";

export function MarketplaceCard({ entry, onSelect, onOpenService }: {
  entry: MarketEntry;
  onSelect: (id: string) => void;
  onOpenService: (id: string, tab?: ServiceTab) => void;
}) {
  const usage = primaryUsageAction(entry);
  const capabilities = entry.capabilities;
  const counts = [
    ["应用", capabilities.apps ?? 0],
    ["工具", capabilities.playgroundTools ?? capabilities.tools],
    ["资源", capabilities.resources],
    ["提示词", capabilities.prompts],
  ] as const;
  const visibleCounts = counts.filter(([, count]) => count > 0);

  return <CatalogCard source={marketSourceSummary(entry)} title={entry.displayName} identifier={entry.mcpId} description={entry.metadata?.description} onSelect={() => onSelect(entry.id)}
    status={<span className="inline-flex flex-none items-center gap-1.5 text-copy"><span aria-hidden="true" className={`size-1.5 rounded-full ${marketStatusTone(entry)}`} />{marketStatusLabel(entry)}</span>}
    action={usage && <Button size="sm" variant="primary" onClick={() => onOpenService(usage.service.id, usage.action.tab)}>{usage.action.label}</Button>}>
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-xs text-copy" aria-label="MCP 能力概览">
      {capabilities.known && visibleCounts.length > 0 ? visibleCounts.map(([label, count]) => <span key={label}><strong className="mr-1 font-semibold tabular-nums text-ink">{count}</strong>{label}</span>) : <span className="text-muted">{capabilities.known ? "暂无已发现的能力" : "尚无能力快照"}</span>}
      {entry.deploymentCount > 0 && <span className="text-muted">{entry.deploymentCount} 个部署实例</span>}
    </div>
    {Boolean(entry.metadata?.categories?.length || entry.metadata?.tags?.length) && <div className="flex flex-wrap gap-2 text-xs">
      {entry.metadata?.categories?.slice(0, 2).map((category) => <span key={`category:${category}`} className="max-w-full truncate rounded bg-accent-soft px-2 py-0.5 text-accent" title={category}>{category}</span>)}
      {entry.metadata?.tags?.slice(0, 3).map((tag) => <span key={`tag:${tag}`} className="max-w-full truncate py-0.5 text-muted" title={tag}>#{tag}</span>)}
    </div>}
  </CatalogCard>;
}
