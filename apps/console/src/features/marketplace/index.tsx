import { useDeferredValue } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, ArrowUpRight, RefreshCw, Search, Store } from "lucide-react";
import { ApiError, apiErrorMessage, type ApiClient } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import type { PlatformMode } from "../../model";
import type { ServiceTab } from "../../app/navigation/console-location";
import { Button } from "../../components/button";
import { SelectControl } from "../../components/common";
import { ContentLoading } from "../../components/content-loading";
import { EmptyState } from "../../components/empty-state";
import { EntityCard } from "../../components/entity-card";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";
import { MarketplaceDetail } from "./marketplace-detail";
import { marketEntryQuery, marketplaceQuery } from "./marketplace-queries";
import { MarketReleasePanel, supportsMarketReleases } from "./release-panel";
import { defaultMarketplaceFilters, MARKET_PAGE_SIZE, marketSourceLabel, marketSourceSummary, marketStatusLabel, marketStatusTone, type MarketplaceFilters } from "./model";
import { PrimaryUsageButton } from "./service-actions";

type Props = {
  api: ApiClient;
  platformMode?: PlatformMode;
  selectedId?: string;
  filters: MarketplaceFilters;
  onFiltersChange: (filters: MarketplaceFilters) => void;
  onSelect: (id?: string) => void;
  onOpenService: (id: string, tab?: ServiceTab) => void;
  onOpenRepository: (id: string) => void;
};

export function MarketplaceView({ api, platformMode, selectedId, filters, onFiltersChange, onSelect, onOpenService, onOpenRepository }: Props) {
  const scope = useManagementScope();
  const deferredFilters = useDeferredValue(filters);
  const list = useQuery({ ...marketplaceQuery(api, scope, deferredFilters), enabled: !selectedId });
  const detail = useQuery(marketEntryQuery(api, scope, selectedId ?? ""));
  const active = selectedId ? detail : list;
  const denied = active.error instanceof ApiError && [401, 403].includes(active.error.status);
  const snapshot = denied ? undefined : list.data;
  const entry = denied ? undefined : detail.data;
  const error = active.error ? apiErrorMessage(active.error) : undefined;
  const update = (next: Partial<MarketplaceFilters>) => onFiltersChange({ ...filters, ...next, page: 0 });
  const changed = Boolean(filters.query || filters.category || filters.source);

  if (selectedId) return <>
    {detail.isPending && <ContentLoading label="正在读取 MCP 资料…" />}
    {error && <InlineNotice tone="danger" className="mb-4">{detail.error instanceof ApiError && detail.error.status === 404 ? "该 MCP 目录条目已不存在，请返回市场选择其他条目。" : `读取 MCP 资料失败：${error}`}
      <div className="mt-2 flex gap-2"><Button size="sm" onClick={() => onSelect()}><ArrowLeft aria-hidden="true" size={14} />返回市场</Button><Button size="sm" disabled={detail.isFetching} onClick={() => void detail.refetch()}>重试</Button></div>
    </InlineNotice>}
    {entry && <MarketplaceDetail entry={entry} platformMode={platformMode} onBack={() => onSelect()} onOpenService={onOpenService} onOpenRepository={onOpenRepository}
      refreshing={detail.isFetching} onRefresh={() => void detail.refetch()}
      releases={supportsMarketReleases(entry) ? <MarketReleasePanel key={entry.id} api={api} entry={entry} platformMode={platformMode} onOpenRepository={onOpenRepository} onOpenService={onOpenService} /> : undefined} />}
  </>;

  const categories = [...new Set([...(snapshot?.categories ?? []), ...(filters.category ? [filters.category] : [])])];
  const sources = [...new Set([...(snapshot?.sources ?? []), ...(filters.source ? [filters.source] : [])])];
  const pageStart = snapshot && snapshot.total > 0 ? snapshot.offset + 1 : 0;
  const pageEnd = snapshot ? snapshot.offset + snapshot.items.length : 0;

  return <div className="flex min-h-0 flex-1 flex-col">
    <PageIntro className="mb-4 flex-none" title="内部 MCP 能力目录" description="按业务用途查找应用与工具，使用已有服务，查看接入条件和维护信息。"
      actions={<Button size="sm" disabled={list.isFetching} onClick={() => void list.refetch()}><RefreshCw aria-hidden="true" size={15} className={list.isFetching ? "motion-safe:animate-spin" : undefined} />刷新目录</Button>} />
    <div className="mb-4 flex flex-none flex-wrap items-center gap-2">
      <label className="relative min-w-52 flex-1"><Search aria-hidden="true" size={16} className="pointer-events-none absolute left-3 top-3 text-muted" />
        <input type="search" maxLength={200} value={filters.query} onChange={(event) => update({ query: event.currentTarget.value })} aria-label="搜索 MCP 市场" placeholder="搜索名称、用途或标签…" className="form-field__control h-10 w-full pl-9" />
      </label>
      <SelectControl className="w-40 max-sm:flex-1" value={filters.category} onChange={(category) => update({ category })} ariaLabel="筛选 MCP 分类" options={[{ value: "", label: "全部分类" }, ...categories.map((value) => ({ value, label: value }))]} />
      <SelectControl className="w-40 max-sm:flex-1" value={filters.source} onChange={(source) => update({ source })} ariaLabel="筛选 MCP 来源" options={[{ value: "", label: "全部来源" }, ...sources.map((value) => ({ value, label: marketSourceLabel(value) }))]} />
      {changed && <Button size="sm" onClick={() => onFiltersChange(defaultMarketplaceFilters)}>清除筛选</Button>}
    </div>
    {error && <InlineNotice tone="danger" className="mb-4">读取市场目录失败：{error}{snapshot ? "。下方保留上次成功读取的数据。" : ""}<Button size="sm" className="ml-3" disabled={list.isFetching} onClick={() => void list.refetch()}>重试</Button></InlineNotice>}
    <div className="min-h-0 flex-1 pb-4 lg:overflow-y-auto lg:overscroll-contain lg:pr-1" aria-busy={list.isFetching}>
      {list.isPending && <ContentLoading label="正在读取 MCP 市场…" />}
      {snapshot && <>
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2 text-xs text-muted"><span>共 {snapshot.total} 个 MCP</span>{list.isFetching && <span role="status">正在更新目录…</span>}</div>
        {snapshot.items.length ? <div className="grid grid-cols-1 items-start gap-4 md:grid-cols-2 2xl:grid-cols-3">{snapshot.items.map((item) => <EntityCard key={item.id}
          eyebrow={marketSourceSummary(item)} title={<span className="break-words">{item.displayName}</span>}
          description={<><span className="mb-2 block truncate font-mono text-xs text-muted">{item.mcpId}</span><span className="line-clamp-3">{item.metadata?.description || "暂未提供用途说明，可查看来源和接入要求。"}</span></>}
          actions={<><PrimaryUsageButton entry={item} onOpen={onOpenService} /><Button size="sm" onClick={() => onSelect(item.id)}>查看详情<ArrowUpRight aria-hidden="true" size={14} /></Button></>}
          meta={<div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-xs"><span className="inline-flex items-center gap-1.5"><span className={`size-1.5 rounded-full ${marketStatusTone(item)}`} />{marketStatusLabel(item)}</span>
            {item.deploymentCount > 0 && <span>{item.deploymentCount} 个部署实例</span>}
            {item.metadata?.categories?.slice(0, 2).map((category) => <span key={`category:${category}`} className="max-w-36 truncate rounded bg-accent-soft px-2 py-0.5 text-accent" title={category}>{category}</span>)}
            {item.metadata?.tags?.slice(0, 3).map((tag) => <span key={`tag:${tag}`} className="max-w-36 truncate text-muted" title={tag}>#{tag}</span>)}
          </div>} />)}</div>
          : <EmptyState icon={Store} title={changed ? "没有符合条件的 MCP" : filters.page ? "当前页没有 MCP" : "还没有收录 MCP"}
            text={changed ? "调整搜索、分类或来源筛选后重试。" : "目录来自已同步的仓库、本地源码和已登记的外部服务。"}
            action={changed ? <Button onClick={() => onFiltersChange(defaultMarketplaceFilters)}>清除筛选</Button> : filters.page ? <Button onClick={() => onFiltersChange({ ...filters, page: 0 })}>返回第一页</Button> : undefined} />}
        {snapshot.total > MARKET_PAGE_SIZE && <nav className="mt-5 flex items-center justify-between gap-3 border-t border-border-subtle pt-4 text-xs text-muted" aria-label="市场目录分页">
          <span>{pageStart}–{pageEnd} / {snapshot.total}</span><div className="flex gap-2"><Button size="sm" disabled={list.isFetching || filters.page === 0} onClick={() => onFiltersChange({ ...filters, page: filters.page - 1 })}>上一页</Button><Button size="sm" disabled={list.isFetching || snapshot.offset + snapshot.items.length >= snapshot.total} onClick={() => onFiltersChange({ ...filters, page: filters.page + 1 })}>下一页</Button></div>
        </nav>}
      </>}
    </div>
  </div>;
}
