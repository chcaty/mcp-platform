import { useMemo } from "react";
import { ArrowRight, Boxes, Clipboard, GitBranch, PencilLine, Plus } from "lucide-react";
import type { ApiClient, PlatformMode, ServerSnapshot } from "../../model";
import { isAppOnlyTool } from "../../lib/mcp-capabilities";
import { cx } from "../../lib/classnames";
import { EmptyState } from "../../components/empty-state";
import { ContentLoading } from "../../components/content-loading";
import { EntityCard } from "../../components/entity-card";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";
import { PageBody } from "../../components/page-shell";
import { publicationAddress } from "./publication-model";
import { PublicationEditor } from "./publication-editor";
import { useToolPublications } from "./use-tool-publications";
import { Button } from "../../components/button";

export function ToolPublicationsView({ api, servers, platformMode, onServersChanged, onOpenServices, onOpenRepositories }: {
  api: ApiClient;
  servers: ServerSnapshot[];
  platformMode?: PlatformMode;
  onServersChanged: () => Promise<void>;
  onOpenServices: () => void;
  onOpenRepositories: () => void;
}) {
  const editor = useToolPublications(api, platformMode);
  const { publications, error, loadError, message, dismissMessage, loading, editorOpen, copiedId, refresh, startCreate, selectPublication, copyAddress } = editor;
  const selectableServers = useMemo(() => servers
    .filter((server) => server.status === "connected")
    .map((server) => ({ ...server, tools: server.tools.filter((tool) => !isAppOnlyTool(tool)) }))
    .filter((server) => server.tools.length > 0), [servers]);
  return <>
    <PageBody>
      <PageIntro className="mb-4 flex-none" title="独立 MCP 入口" description="按需选择、重命名和聚合已注册服务的普通工具，提供独立 MCP 调用入口。" actions={publications.length > 0 ? <Button variant="primary" onClick={startCreate} disabled={selectableServers.length === 0}><Plus aria-hidden="true" size={15} />新建工具组合</Button> : undefined} />
      {(error || loadError) && !editorOpen && <InlineNotice className="mb-4" tone="danger">{error ?? loadError}<Button size="sm" className="ml-3" onClick={() => void refresh().catch(() => undefined)} disabled={loading}>重试加载</Button></InlineNotice>}
      {message && !editorOpen && <InlineNotice className="mb-4" tone="success" onDismiss={dismissMessage} autoDismissMs={4_000}>{message}</InlineNotice>}
      {selectableServers.length === 0 && publications.length > 0 && <InlineNotice className="mb-4" tone="info">当前没有可组合的普通工具。已有工具组合仍可查看；接入提供普通工具的服务后可以新建。</InlineNotice>}
      {loading && publications.length === 0 ? <ContentLoading label="正在加载工具组合…" /> : loadError && publications.length === 0 ? <EmptyState icon={Boxes} title="工具组合加载失败" text="请重试读取已保存的工具组合。" /> : publications.length === 0 ? <EmptyState icon={Boxes} title={selectableServers.length ? "还没有工具组合" : "暂无可组合的工具"} text={selectableServers.length ? "选择已有 MCP 工具，组合为独立入口。" : platformMode?.capabilities.repositories ? "先从仓库同步、构建并部署提供普通工具的 MCP，或接入外部服务。" : "当前连接的服务没有普通工具。请先接入或启动提供普通工具的 MCP 服务。"} action={selectableServers.length ? <Button variant="primary" onClick={startCreate}><Plus aria-hidden="true" size={14} />新建工具组合</Button> : platformMode?.capabilities.repositories ? <><Button variant="primary" onClick={onOpenRepositories}><GitBranch aria-hidden="true" size={15} />查看仓库</Button><Button onClick={onOpenServices}>查看服务<ArrowRight aria-hidden="true" size={15} /></Button></> : <Button onClick={onOpenServices}>查看服务<ArrowRight aria-hidden="true" size={15} /></Button>} />
        : <section className="min-h-0 flex-1 space-y-3 pb-4 lg:overflow-y-auto lg:overscroll-contain lg:pr-1" aria-label="工具组合列表">{publications.map((publication) => <EntityCard key={publication.id} className="[content-visibility:auto] [contain-intrinsic-size:auto_152px]"
          eyebrow={<><span className={cx("size-2 flex-none rounded-full", publication.enabled && publication.activeRevision ? "bg-success" : "bg-disabled")} />{publication.activeRevision ? `配置修订 ${publication.activeRevision.revision}` : "尚未应用"}</>}
          title={publication.displayName}
          description={publication.description}
          actions={<>{publication.activeRevision && <Button className="max-sm:flex-1" onClick={() => void copyAddress(publication)}><Clipboard aria-hidden="true" size={14} />{copiedId === publication.id ? "已复制" : "复制地址"}</Button>}<Button className="max-sm:flex-1" onClick={() => selectPublication(publication)}><PencilLine aria-hidden="true" size={14} />编辑</Button></>}
          meta={<><code className="mono" translate="no">{publication.id}</code><span>草稿 {publication.draft.length} 个工具</span>{publication.activeRevision && <span>生效 {publication.activeRevision.tools.length} 个工具</span>}<span>{publication.enabled ? "入口已启用" : "入口已停用"}</span>{publication.activeRevision && <code className="mono min-w-0 truncate" translate="no">{publicationAddress(publication, platformMode)}</code>}</>}
        />)}</section>}
    </PageBody>
    {editorOpen && <PublicationEditor editor={editor} servers={servers} selectableServers={selectableServers} platformMode={platformMode} onServersChanged={onServersChanged} />}
  </>;
}
