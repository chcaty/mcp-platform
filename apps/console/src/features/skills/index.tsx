import { useDeferredValue, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { BookOpen } from "lucide-react";
import { ApiError, apiErrorMessage, type ApiClient } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import { Button } from "../../components/button";
import { CatalogCard } from "../../components/catalog-card";
import { CatalogListLayout } from "../../components/catalog-layout";
import { ContentLoading } from "../../components/content-loading";
import { EmptyState } from "../../components/empty-state";
import { InlineNotice } from "../../components/inline-notice";
import { Pagination } from "../../components/pagination";
import { SearchField } from "../../components/search-field";
import { SelectControl } from "../../components/select-control";
import { SkillDetailView } from "./skill-detail";
import { SKILL_PAGE_SIZE, skillKeys, skillsQuery } from "./queries";
import { useRepositoryEvents, type RepositoryEventConnection } from "../repositories/use-repository-events";

export type SkillFilters = { query: string; repoId: string; page: number };
export const defaultSkillFilters: SkillFilters = { query: "", repoId: "", page: 0 };

type Props = {
  api: ApiClient;
  selectedId?: string;
  onSelect: (id?: string) => void;
  onOpenRepository: (id: string) => void;
  repositoryId?: string;
  repositoriesEnabled?: boolean;
  filters?: SkillFilters;
  onFiltersChange?: (filters: SkillFilters) => void;
};

export function SkillsView(props: Props) {
  const [localFilters, setLocalFilters] = useState(defaultSkillFilters);
  return props.selectedId
    ? <SkillDetailView key={props.selectedId} api={props.api} id={props.selectedId} onBack={() => props.onSelect()} onOpenRepository={props.onOpenRepository} />
    : <SkillListView {...props} filters={props.filters ?? localFilters} onFiltersChange={props.onFiltersChange ?? setLocalFilters} />;
}

function SkillListView({ api, onSelect, repositoryId, repositoriesEnabled = false, filters, onFiltersChange }: Props & {
  filters: SkillFilters; onFiltersChange: (filters: SkillFilters) => void;
}) {
  const scope = useManagementScope();
  const [, setConnection] = useState<RepositoryEventConnection>();
  useRepositoryEvents(repositoriesEnabled, repositoryId, setConnection, skillKeys.all(scope));
  const deferred = useDeferredValue(filters);
  const list = useQuery(skillsQuery(api, scope, deferred.query, repositoryId ?? deferred.repoId, deferred.page));
  const client = useQueryClient();
  const refresh = () => void client.fetchQuery({ ...skillsQuery(api, scope, deferred.query, repositoryId ?? deferred.repoId, deferred.page, true), staleTime: 0 }).catch(() => {});
  const snapshot = list.error instanceof ApiError && [401, 403].includes(list.error.status) ? undefined : list.data;
  const changed = Boolean(filters.query || filters.repoId);
  const update = (next: Partial<SkillFilters>) => onFiltersChange({ ...filters, ...next, page: 0 });
  const sources = [...new Set([...(snapshot?.sources ?? []), ...(filters.repoId ? [filters.repoId] : [])])];
  const pageStart = snapshot && snapshot.total > 0 ? snapshot.offset + 1 : 0;
  return <CatalogListLayout title="发现 Skills" description="浏览团队维护的操作指南、脚本与参考资料。" refreshing={list.isFetching} onRefresh={refresh}
    toolbar={<>
      <SearchField className="min-w-52 flex-1 max-sm:basis-full" type="search" label="搜索 Skills" maxLength={200} value={filters.query} onChange={(event) => update({ query: event.currentTarget.value })} placeholder="搜索名称、用途或目录…" />
      {!repositoryId && repositoriesEnabled && <SelectControl className="w-40 max-sm:flex-1" ariaLabel="筛选 Skill 来源仓库" value={filters.repoId} onChange={(repoId) => update({ repoId })}
        options={[{ value: "", label: "全部仓库" }, ...sources.map((value) => ({ value, label: value }))]} />}
      {changed && <Button size="sm" onClick={() => onFiltersChange(defaultSkillFilters)}>清除筛选</Button>}
    </>}
    notices={<>
      {list.error && <InlineNotice tone="danger" className="mb-4">读取 Skill 目录失败：{apiErrorMessage(list.error)}{snapshot ? "。下方保留上次成功读取的数据。" : ""}<Button size="sm" className="ml-3" disabled={list.isFetching} onClick={refresh}>重试</Button></InlineNotice>}
      {snapshot?.issues?.map((issue) => <InlineNotice key={issue.subdir + issue.message} className="mb-2" tone="warning">{issue.subdir} · {issue.message}</InlineNotice>)}
    </>}>
    {list.isPending && <ContentLoading label="正在读取 Skills…" />}
    {snapshot && <>
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2 text-xs text-muted"><span>共 {snapshot.total} 个 Skill</span>{list.isFetching && <span role="status">正在更新目录…</span>}</div>
      {snapshot.items.length ? <div className="grid grid-cols-1 gap-4 md:grid-cols-2 2xl:grid-cols-3">
        {snapshot.items.map((item) => <CatalogCard key={item.id} source={item.source === "local" ? "本地源码" : `Git 仓库 · ${item.repoId}`} title={item.name} identifier={item.path} description={item.description} onSelect={() => onSelect(item.id)}>
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-xs text-copy"><span>版本 <span className="font-mono">{item.commit.replace(/^local-/, "").slice(0, 8)}</span></span>{item.license && <span>{item.license}</span>}</div>
        </CatalogCard>)}
      </div> : <EmptyState icon={BookOpen} title={changed ? "没有符合条件的 Skill" : filters.page ? "当前页没有 Skill" : "还没有收录 Skill"}
        text={changed ? "调整搜索或来源筛选后重试。" : repositoriesEnabled ? "在设置的源码仓库中选择 Skills 或 MCP 与 Skills，保存并同步后会展示发现的内容。" : "在本机源码目录内放入包含 SKILL.md 的 Skill 目录，刷新后即可浏览。"}
        action={changed ? <Button onClick={() => onFiltersChange(defaultSkillFilters)}>清除筛选</Button> : filters.page ? <Button onClick={() => onFiltersChange({ ...filters, page: 0 })}>返回第一页</Button> : undefined} />}
      {snapshot.total > SKILL_PAGE_SIZE && <Pagination className="mt-5 justify-between border-t border-border-subtle pt-4" label="Skill 目录分页"
        summary={<span>{pageStart}–{snapshot.offset + snapshot.items.length} / {snapshot.total}</span>}
        previousDisabled={list.isFetching || filters.page === 0} nextDisabled={list.isFetching || snapshot.offset + snapshot.items.length >= snapshot.total}
        onPrevious={() => onFiltersChange({ ...filters, page: filters.page - 1 })} onNext={() => onFiltersChange({ ...filters, page: filters.page + 1 })} />}
    </>}
  </CatalogListLayout>;
}
