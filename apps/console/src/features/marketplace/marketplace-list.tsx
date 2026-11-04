import { useDeferredValue } from "react";
import { useQuery } from "@tanstack/react-query";
import { RefreshCw, Store } from "lucide-react";
import { ApiError, apiErrorMessage, type ApiClient } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import type { ServiceTab } from "../../app/navigation/console-location";
import { Button } from "../../components/button";
import { SelectControl } from "../../components/select-control";
import { ContentLoading } from "../../components/content-loading";
import { EmptyState } from "../../components/empty-state";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";
import { SearchField } from "../../components/search-field";
import { PageBody } from "../../components/page-shell";
import { Pagination } from "../../components/pagination";
import { MarketplaceCard } from "./marketplace-card";
import { marketplaceQuery } from "./marketplace-queries";
import { defaultMarketplaceFilters, MARKET_PAGE_SIZE, marketSourceLabel, type MarketplaceFilters } from "./model";

type Props = {
  api: ApiClient;
  filters: MarketplaceFilters;
  onFiltersChange: (filters: MarketplaceFilters) => void;
  onSelect: (id?: string) => void;
  onOpenService: (id: string, tab?: ServiceTab) => void;
};

/** The catalog owns its query and filters; the page entry point owns navigation. */
export function MarketplaceListView({ api, filters, onFiltersChange, onSelect, onOpenService }: Props) {
  const scope = useManagementScope();
  const deferredFilters = useDeferredValue(filters);
  const list = useQuery(marketplaceQuery(api, scope, deferredFilters));
  const denied = list.error instanceof ApiError && [401, 403].includes(list.error.status);
  const snapshot = denied ? undefined : list.data;
  const error = list.error ? apiErrorMessage(list.error) : undefined;
  const update = (next: Partial<MarketplaceFilters>) => onFiltersChange({ ...filters, ...next, page: 0 });
  const changed = Boolean(filters.query || filters.category || filters.source);
  const categories = [...new Set([...(snapshot?.categories ?? []), ...(filters.category ? [filters.category] : [])])];
  const sources = [...new Set([...(snapshot?.sources ?? []), ...(filters.source ? [filters.source] : [])])];
  const pageStart = snapshot && snapshot.total > 0 ? snapshot.offset + 1 : 0;
  const pageEnd = snapshot ? snapshot.offset + snapshot.items.length : 0;

  return <PageBody>
    <PageIntro className="mb-4 flex-none" title="发现应用与工具" description="查找内部 MCP 能力，直接使用已运行的服务，查看来源与接入信息。"
      actions={<Button disabled={list.isFetching} onClick={() => void list.refetch()}><RefreshCw aria-hidden="true" size={15} className={list.isFetching ? "motion-safe:animate-spin" : undefined} />刷新目录</Button>} />
    <div className="mb-4 flex flex-none flex-wrap items-center gap-2">
      <SearchField className="min-w-52 flex-1 max-sm:basis-full" label="搜索 MCP 市场" type="search" maxLength={200} value={filters.query} onChange={(event) => update({ query: event.currentTarget.value })} placeholder="搜索名称、用途或标签…" />
      <SelectControl className="w-40 max-sm:flex-1" value={filters.category} onChange={(category) => update({ category })} ariaLabel="筛选 MCP 分类" options={[{ value: "", label: "全部分类" }, ...categories.map((value) => ({ value, label: value }))]} />
      <SelectControl className="w-40 max-sm:flex-1" value={filters.source} onChange={(source) => update({ source })} ariaLabel="筛选 MCP 来源" options={[{ value: "", label: "全部来源" }, ...sources.map((value) => ({ value, label: marketSourceLabel(value) }))]} />
      {changed && <Button size="sm" onClick={() => onFiltersChange(defaultMarketplaceFilters)}>清除筛选</Button>}
    </div>
    {error && <InlineNotice tone="danger" className="mb-4">读取市场目录失败：{error}{snapshot ? "。下方保留上次成功读取的数据。" : ""}<Button size="sm" className="ml-3" disabled={list.isFetching} onClick={() => void list.refetch()}>重试</Button></InlineNotice>}
    <div className="min-h-0 flex-1 pb-4 lg:overflow-y-auto lg:overscroll-contain lg:pr-1" aria-busy={list.isFetching}>
      {list.isPending && <ContentLoading label="正在读取 MCP 市场…" />}
      {snapshot && <>
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2 text-xs text-muted"><span>共 {snapshot.total} 个 MCP</span>{list.isFetching && <span role="status">正在更新目录…</span>}</div>
        {snapshot.items.length ? <div className="grid grid-cols-1 gap-4 md:grid-cols-2 2xl:grid-cols-3">{snapshot.items.map((item) => <MarketplaceCard key={item.id} entry={item} onSelect={onSelect} onOpenService={onOpenService} />)}</div>
          : <EmptyState icon={Store} title={changed ? "没有符合条件的 MCP" : filters.page ? "当前页没有 MCP" : "还没有收录 MCP"}
            text={changed ? "调整搜索、分类或来源筛选后重试。" : "目录来自已同步的仓库、本地源码和已登记的外部服务。"}
            action={changed ? <Button onClick={() => onFiltersChange(defaultMarketplaceFilters)}>清除筛选</Button> : filters.page ? <Button onClick={() => onFiltersChange({ ...filters, page: 0 })}>返回第一页</Button> : undefined} />}
        {snapshot.total > MARKET_PAGE_SIZE && <Pagination className="mt-5 justify-between border-t border-border-subtle pt-4" label="市场目录分页"
          summary={<span>{pageStart}–{pageEnd} / {snapshot.total}</span>}
          previousDisabled={list.isFetching || filters.page === 0} nextDisabled={list.isFetching || snapshot.offset + snapshot.items.length >= snapshot.total}
          onPrevious={() => onFiltersChange({ ...filters, page: filters.page - 1 })} onNext={() => onFiltersChange({ ...filters, page: filters.page + 1 })} />}
      </>}
    </div>
  </PageBody>;
}
