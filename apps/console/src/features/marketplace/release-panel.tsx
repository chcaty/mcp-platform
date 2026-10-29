import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ExternalLink, GitBranch, PackageCheck, RefreshCw, Undo2 } from "lucide-react";
import { ApiError, apiErrorMessage, type ApiClient } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import type { MarketEntry, MarketRelease, PlatformMode } from "../../model";
import { Button, buttonClass } from "../../components/button";
import { ContentLoading } from "../../components/content-loading";
import { EmptyState } from "../../components/empty-state";
import { InlineNotice } from "../../components/inline-notice";
import { SectionHeading } from "../../components/section-heading";
import { ReleaseEditor, ReleaseWithdrawal } from "./release-editor";
import { RELEASE_PAGE_SIZE, releasesQuery } from "./release-queries";
import { ReleaseQuality } from "./release-quality";
import { useReleaseWorkflow } from "./use-release-workflow";
import { documentationHref } from "./model";

export function supportsMarketReleases(entry: MarketEntry): boolean {
  return entry.origins.some((origin) => ["repository", "deployment", "release"].includes(origin.type));
}

function ReleaseRecord({ release, canOpenRepository, busy, onOpenRepository, onWithdraw }: {
  release: MarketRelease; canOpenRepository: boolean; busy: boolean;
  onOpenRepository: (id: string) => void; onWithdraw: (release: MarketRelease) => void;
}) {
  const documentation = documentationHref(release.metadata?.documentationUrl);
  return <article className="border-t border-border-subtle py-4 first:border-t-0" aria-label={`发行版本 ${release.version}`}>
    <div className="flex flex-wrap items-start justify-between gap-3">
      <div className="min-w-0"><div className="flex flex-wrap items-center gap-2"><h4 className="break-all text-sm font-semibold text-ink">{release.version}</h4><span className={`rounded px-2 py-0.5 text-xs ${release.status === "published" ? "bg-success-soft text-success" : "bg-surface-muted text-muted"}`}>{release.status === "published" ? "已发布" : "已撤回"}</span></div><p className="mt-1 text-xs text-muted">发布于 {new Date(release.publishedAt).toLocaleString("zh-CN")}</p></div>
      <div className="flex flex-wrap gap-2">{release.status === "published" && canOpenRepository && <Button size="sm" onClick={() => onOpenRepository(release.repoId)}><GitBranch aria-hidden="true" size={14} />前往仓库</Button>}
        {release.status === "published" && <Button size="sm" tone="danger" disabled={busy} onClick={() => onWithdraw(release)}><Undo2 aria-hidden="true" size={14} />撤回上架</Button>}
      </div>
    </div>
    {release.notes && <p className="mt-3 whitespace-pre-wrap break-words text-[13px] leading-6 text-copy">{release.notes}</p>}
    <dl className="mt-3 grid gap-x-4 gap-y-2 text-xs sm:grid-cols-[90px_minmax(0,1fr)]"><dt className="text-muted">发行提交</dt><dd className="break-all font-mono text-copy">{release.commit}</dd><dt className="text-muted">镜像摘要</dt><dd className="break-all font-mono text-copy">{release.digest}</dd><dt className="text-muted">来源构建</dt><dd className="break-all font-mono text-copy">{release.buildId}</dd></dl>
    {release.status === "withdrawn" && <p className="mt-3 whitespace-pre-wrap break-words text-xs leading-5 text-muted">撤回于 {release.withdrawnAt ? new Date(release.withdrawnAt).toLocaleString("zh-CN") : "未记录时间"} · {release.withdrawReason || "未记录原因"}</p>}
    <details className="mt-3 rounded-ui border border-border-subtle px-3 py-2 text-xs text-copy"><summary className="cursor-pointer">查看发行资料与检查快照</summary><div className="mt-3 space-y-3">
      <p className="text-xs leading-5 text-muted">以下资料固定在发行版本中，与仓库当前源码和当前服务状态分别记录。</p>
      {release.metadata?.description && <p className="whitespace-pre-wrap text-[13px] leading-6">{release.metadata.description}</p>}
      {release.metadata?.maintainer && <p className="text-xs text-muted">发行维护者 · {release.metadata.maintainer}</p>}
      {Boolean(release.metadata?.categories?.length) && <p className="break-words text-xs text-muted">发行分类 · {release.metadata?.categories?.join(" · ")}</p>}
      {Boolean(release.metadata?.tags?.length) && <p className="break-words text-xs text-muted">发行标签 · {release.metadata?.tags?.join(" · ")}</p>}
      {documentation && <a className={buttonClass({ size: "sm" })} href={documentation} target="_blank" rel="noopener noreferrer"><ExternalLink aria-hidden="true" size={14} />发行版本文档</a>}
      {release.metadata?.setupInstructions && <div><h5 className="text-xs font-medium">发行配置说明</h5><p className="mt-1 whitespace-pre-wrap break-words text-xs leading-5 text-copy">{release.metadata.setupInstructions}</p></div>}
      <ReleaseQuality quality={release.quality} snapshot />
    </div></details>
  </article>;
}

type PanelProps = {
  api: ApiClient; entry: MarketEntry; platformMode?: PlatformMode; onOpenRepository: (id: string) => void;
  onOpenService?: (id: string) => void;
};

/** Each source and management scope owns its drafts and in-flight commands. */
export function MarketReleasePanel(props: PanelProps) {
  const scope = useManagementScope();
  return <ReleasePanelContent key={JSON.stringify([scope, props.entry.id])} {...props} scope={scope} />;
}

/** Release records are separate from running instances and tool publications. */
function ReleasePanelContent({ api, entry, platformMode, onOpenRepository, onOpenService, scope }: PanelProps & { scope: string }) {
  const [page, setPage] = useState(0);
  const query = useQuery(releasesQuery(api, scope, entry.id, page));
  const readDenied = query.error instanceof ApiError && [401, 403].includes(query.error.status);
  const workflow = useReleaseWorkflow(api, entry, () => setPage(0), readDenied);
  const denied = workflow.denied || readDenied;
  const snapshot = denied ? undefined : query.data;
  const canCreate = platformMode?.capabilities.repositories === true;
  const listError = query.error ? apiErrorMessage(query.error) : undefined;
  const refresh = async () => { const result = await query.refetch(); if (!result.error) workflow.clearDenied(); };
  return <section className="panel" aria-label="MCP 发行版本">
    <SectionHeading title="发行版本" level={3} description="固定已部署产物、发行资料与检查证据；上架状态独立于运行实例和工具组合。"
      aside={<div className="flex flex-wrap gap-2"><Button size="sm" onClick={refresh} disabled={query.isFetching}><RefreshCw aria-hidden="true" size={14} className={query.isFetching ? "motion-safe:animate-spin" : undefined} />刷新版本</Button>{canCreate && !denied && <Button size="sm" variant="primary" disabled={Boolean(workflow.busy) || !workflow.instances.length} onClick={workflow.openEditor}><PackageCheck aria-hidden="true" size={14} />发布新版本</Button>}</div>} />
    {canCreate && !denied && !workflow.instances.length && <p className="mt-3 text-xs leading-5 text-muted">发布前需要一个健康且记录了固定提交与镜像摘要的部署实例，请先在仓库中完成构建、部署和连接检查。</p>}
    {workflow.notice && <InlineNotice className="mt-3" tone="success">{workflow.notice}</InlineNotice>}
    {workflow.error && !workflow.editorOpen && !workflow.withdrawing && <InlineNotice className="mt-3" tone="danger">{workflow.error}</InlineNotice>}
    {listError && <InlineNotice className="mt-3" tone="danger">读取发行版本失败：{listError}{snapshot ? "。下方保留上次读取的历史。" : ""}</InlineNotice>}
    {query.isPending && <ContentLoading label="正在读取发行版本…" />}
    {snapshot && <>
      {snapshot.items.length ? <div className="mt-3">{snapshot.items.map((release) => <ReleaseRecord key={release.id} release={release} canOpenRepository={canCreate} busy={Boolean(workflow.busy)} onOpenRepository={onOpenRepository} onWithdraw={workflow.openWithdraw} />)}</div>
        : <EmptyState title={page ? "当前页没有发行版本" : "尚未发布发行版本"} text="构建或部署成功不会自动上架；检查产物后，由管理员确认发布固定版本。" action={page ? <Button size="sm" onClick={() => setPage(0)}>返回第一页</Button> : undefined} />}
      {(snapshot.total > RELEASE_PAGE_SIZE || page > 0) && <nav className="mt-3 flex flex-wrap items-center justify-between gap-3 border-t border-border-subtle pt-3 text-xs text-muted" aria-label="发行版本分页"><span>共 {snapshot.total} 个版本 · 第 {page + 1} 页</span><div className="flex gap-2"><Button size="sm" disabled={query.isFetching || page === 0} onClick={() => setPage((current) => current - 1)}>上一页</Button><Button size="sm" disabled={query.isFetching || snapshot.offset + snapshot.items.length >= snapshot.total} onClick={() => setPage((current) => current + 1)}>下一页</Button></div></nav>}
    </>}
    {!denied && <><ReleaseEditor name={entry.displayName} workflow={workflow} onOpenService={onOpenService} /><ReleaseWithdrawal workflow={workflow} /></>}
  </section>;
}
