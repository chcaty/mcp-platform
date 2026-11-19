import { useDeferredValue, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { BookOpen, RefreshCw } from "lucide-react";
import { ApiError, apiErrorMessage, type ApiClient } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import { Button } from "../../components/button";
import { ContentLoading } from "../../components/content-loading";
import { EmptyState } from "../../components/empty-state";
import { EntityCard } from "../../components/entity-card";
import { InlineNotice } from "../../components/inline-notice";
import { PageBody } from "../../components/page-shell";
import { PageIntro } from "../../components/page-intro";
import { Pagination } from "../../components/pagination";
import { SearchField } from "../../components/search-field";
import { SelectControl } from "../../components/select-control";
import { SkillDetailView } from "./skill-detail";
import { skillKeys, skillsQuery } from "./queries";
import { useRepositoryEvents, type RepositoryEventConnection } from "../repositories/use-repository-events";

type Props = {
  api: ApiClient;
  selectedId?: string;
  onSelect: (id?: string) => void;
  onOpenRepository: (id: string) => void;
  repositoryId?: string;
  repositoriesEnabled?: boolean;
};

export function SkillsView(props: Props) {
  return props.selectedId
    ? <SkillDetailView key={props.selectedId} api={props.api} id={props.selectedId} onBack={() => props.onSelect()} onOpenRepository={props.onOpenRepository} />
    : <SkillListView {...props} />;
}

function SkillListView({ api, onSelect, repositoryId, repositoriesEnabled = false }: Props) {
  const scope = useManagementScope();
  const [, setConnection] = useState<RepositoryEventConnection>();
  useRepositoryEvents(repositoriesEnabled, repositoryId, setConnection, skillKeys.all(scope));
  const [query, setQuery] = useState("");
  const [repoId, setRepoId] = useState(repositoryId ?? "");
  const [page, setPage] = useState(0);
  const deferred = useDeferredValue(query);
  const list = useQuery(skillsQuery(api, scope, deferred, repositoryId ?? repoId, page));
  const snapshot = list.error instanceof ApiError && [401, 403].includes(list.error.status) ? undefined : list.data;
  return <PageBody>
    <PageIntro className="mb-4 flex-none" title="发现 Skills" description="浏览团队维护的操作指南、脚本与参考资料。"
      actions={<Button onClick={() => void list.refetch()} disabled={list.isFetching}><RefreshCw size={15} aria-hidden="true" />刷新目录</Button>} />
    <div className="mb-4 flex flex-wrap gap-2">
      <SearchField className="min-w-52 flex-1" label="搜索 Skills" maxLength={200} value={query} onChange={(event) => { setQuery(event.target.value); setPage(0); }} placeholder="搜索名称、用途或仓库…" />
      {!repositoryId && repositoriesEnabled && <SelectControl className="w-44" ariaLabel="筛选 Skill 来源仓库" value={repoId} onChange={(value) => { setRepoId(value); setPage(0); }}
        options={[{ value: "", label: "全部仓库" }, ...[...new Set([...(snapshot?.sources ?? []), ...(repoId ? [repoId] : [])])].map((value) => ({ value, label: value }))]} />}
    </div>
    {list.error && <InlineNotice tone="danger" className="mb-4">{apiErrorMessage(list.error)}</InlineNotice>}
    {snapshot?.issues?.map((issue) => <InlineNotice key={issue.subdir + issue.message} className="mb-2" tone="warning">{issue.subdir} · {issue.message}</InlineNotice>)}
    <div className="min-h-0 flex-1 overflow-auto pb-4">
      {list.isPending && <ContentLoading label="正在读取 Skills…" />}
      {snapshot && <>
        <p className="mb-3 text-xs text-muted">共 {snapshot.total} 个 Skill</p>
        {snapshot.items.length ? <div className="grid gap-4 md:grid-cols-2 2xl:grid-cols-3">
          {snapshot.items.map((item) => <EntityCard key={item.id} eyebrow={item.source === "local" ? "本地源码" : item.repoId} title={item.name} description={item.description}
            actions={<Button onClick={() => onSelect(item.id)}>查看详情</Button>}
            meta={<span className="break-all font-mono text-xs">{item.path} · {item.commit.replace(/^local-/, "").slice(0, 8)}</span>} />)}
        </div> : <EmptyState icon={BookOpen} title={query || repoId ? "没有符合条件的 Skill" : page ? "当前页没有 Skill" : "还没有收录 Skill"}
          text={repositoriesEnabled ? "在设置的源码仓库中选择 Skills 或 MCP 与 Skills，保存并同步后会展示发现的内容。" : "在本机源码目录内放入包含 SKILL.md 的 Skill 目录，刷新后即可浏览。"}
          action={query || repoId || page ? <Button onClick={() => { setQuery(""); setRepoId(""); setPage(0); }}>重置筛选</Button> : undefined} />}
        {snapshot.total > 24 && <Pagination className="mt-5" label="Skill 目录分页"
          summary={<span>{snapshot.offset + 1}–{snapshot.offset + snapshot.items.length} / {snapshot.total}</span>}
          previousDisabled={list.isFetching || page === 0} nextDisabled={list.isFetching || snapshot.offset + snapshot.items.length >= snapshot.total}
          onPrevious={() => setPage(page - 1)} onNext={() => setPage(page + 1)} />}
      </>}
    </div>
  </PageBody>;
}
