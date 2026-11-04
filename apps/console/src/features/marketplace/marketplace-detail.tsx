import { ArrowLeft, ExternalLink, GitBranch, RefreshCw } from "lucide-react";
import type { ReactNode } from "react";
import type { ServiceTab } from "../../app/navigation/console-location";
import type { MarketEntry, PlatformMode } from "../../model";
import { Button, buttonClass } from "../../components/button";
import { InlineNotice } from "../../components/inline-notice";
import { PageIntro } from "../../components/page-intro";
import { PageBody } from "../../components/page-shell";
import { MetricStrip } from "../../components/metric-strip";
import { SectionHeading } from "../../components/section-heading";
import { documentationHref, marketServices, marketSourceLabel, marketStateLabel, marketStatusLabel, marketStatusTone } from "./model";
import { ServiceActions } from "./service-actions";

type Props = {
  entry: MarketEntry;
  platformMode?: PlatformMode;
  onBack: () => void;
  onOpenService: (id: string, tab?: ServiceTab) => void;
  onOpenRepository: (id: string) => void;
  onRefresh?: () => void;
  refreshing?: boolean;
  releases?: ReactNode;
};

export function MarketplaceDetail({ entry, platformMode, onBack, onOpenService, onOpenRepository, onRefresh, refreshing, releases }: Props) {
  const metadata = entry.metadata;
  const repository = entry.origins.find((origin) => origin.type === "repository");
  const repoId = entry.origins.find((origin) => origin.repoId)?.repoId;
  const local = entry.origins.some((origin) => origin.type === "local");
  const external = entry.origins.some((origin) => origin.type === "external");
  const instances = entry.instances ?? [];
  const href = documentationHref(metadata?.documentationUrl);
  const repositoryEnabled = platformMode?.capabilities.repositories === true;
  const undeployed = Boolean(repository && entry.deploymentCount === 0);
  const services = marketServices(entry);

  return <PageBody>
    <div className="mb-4 flex-none"><Button size="sm" onClick={onBack}><ArrowLeft aria-hidden="true" size={14} />返回市场</Button></div>
    <PageIntro className="mb-5 flex-none" title={entry.displayName}
      description={<span className="font-mono text-xs text-muted">{entry.mcpId}</span>}
      actions={<>{onRefresh && <Button disabled={refreshing} onClick={onRefresh}><RefreshCw aria-hidden="true" size={15} className={refreshing ? "motion-safe:animate-spin" : undefined} />刷新资料</Button>}{repoId && <Button variant={undeployed ? "primary" : "secondary"} disabled={!repositoryEnabled} onClick={() => onOpenRepository(repoId)}>
        <GitBranch aria-hidden="true" size={15} />{undeployed ? "前往仓库部署" : "查看源码仓库"}
      </Button>}</>} />
    <div className="min-h-0 flex-1 space-y-5 pb-4 lg:overflow-y-auto lg:overscroll-contain lg:pr-1">
      {entry.conflicts.length > 0 && <InlineNotice tone="warning"><strong>来源需要确认</strong><ul className="mt-1 space-y-1">{entry.conflicts.map((conflict, index) => <li key={index}>{conflict}</li>)}</ul><p className="mt-2">请核对同名 MCP 的来源；下方只提供已确认归属的关联服务。</p></InlineNotice>}
      <section className="panel">
        <div className="mb-3 flex flex-wrap items-center gap-x-4 gap-y-2 text-xs text-muted">
          <span className="inline-flex items-center gap-1.5 font-medium text-copy"><span className={`size-1.5 rounded-full ${marketStatusTone(entry)}`} />{marketStatusLabel(entry)}</span>
          <span>{[...new Set(entry.origins.map((origin) => marketSourceLabel(origin.type)))].join(" · ")}</span>
          {repository && <span>{entry.deploymentCount ? `${entry.deploymentCount} 个部署实例` : "尚未部署"}</span>}
        </div>
        <SectionHeading title="用途与说明" level={3} />
        <p className="mt-3 whitespace-pre-wrap break-words text-[13px] leading-6 text-copy">{metadata?.description || "暂未提供用途说明，可从文档或现有服务能力了解此 MCP。"}</p>
        {Boolean(metadata?.categories?.length || metadata?.tags?.length) && <div className="mt-4 flex flex-wrap gap-2">
          {metadata?.categories?.map((category) => <span key={`category:${category}`} className="rounded bg-accent-soft px-2 py-1 text-xs text-accent">{category}</span>)}
          {metadata?.tags?.map((tag) => <span key={`tag:${tag}`} className="rounded bg-surface-muted px-2 py-1 text-xs text-copy">{tag}</span>)}
        </div>}
        <div className="mt-4 flex flex-wrap items-center gap-4 border-t border-border-subtle pt-4 text-[13px]">
          <span className="text-muted">维护者 <span className="ml-1 text-copy">{metadata?.maintainer || "未提供"}</span></span>
          {href ? <a className={buttonClass({ size: "sm" })} href={href} target="_blank" rel="noopener noreferrer"><ExternalLink aria-hidden="true" size={14} />使用文档</a> : <span className="text-xs text-muted">{metadata?.documentationUrl ? "文档链接不可用" : "未提供文档链接"}</span>}
        </div>
      </section>

      <section className="panel"><SectionHeading title="使用入口" level={3} description="选择已关联服务，打开应用、使用工具或查看连接信息。" />
        {services.length ? <div className="mt-4"><ServiceActions services={services} onOpen={onOpenService} legacy={!entry.services} /></div>
          : <p className="mt-3 text-[13px] leading-6 text-muted">暂无已确认归属的运行服务，请从来源对应的部署或连接流程接入。</p>}
      </section>

      <div className="grid gap-5 xl:grid-cols-2">
        <section className="panel"><SectionHeading title="接入要求" level={3} />
          <p className="mt-3 whitespace-pre-wrap break-words text-[13px] leading-6 text-copy">{metadata?.setupInstructions || "暂未提供额外配置说明，请在接入前确认所需凭据和运行依赖。"}</p>
          <p className="mt-3 text-xs leading-5 text-muted">{repository ? "通过仓库中现有的构建和部署流程接入；配置与密钥在部署流程中填写。" : repoId ? instances.length ? "该实例来自仓库部署，可在仓库页查看构建、部署与日志。" : "原来源的发行记录仍然保留，可在下方查看固定版本与上架状态。" : local ? "由本地源码发现和进程托管，运行配置与热重载在现有服务流程中管理。" : external ? "此 MCP 由外部系统运行，平台只负责连接和调用；凭据在服务连接配置中管理。" : "查看关联服务，确认它的来源与接入方式。"}</p>
          {repoId && !repositoryEnabled && <p className="mt-2 text-xs text-warning">当前托管模式未启用仓库构建与部署。</p>}
        </section>
        <section className="panel"><SectionHeading title="已发现的能力" level={3} description="来自已关联运行服务的能力快照，不代表当前源码或未连接端点的全部能力。" />
          {entry.capabilities.known ? <MetricStrip className="mt-4" label="已发现的 MCP 能力" bordered={false} items={[
            { label: "应用", value: entry.capabilities.apps ?? "待确认" },
            { label: "工具", value: entry.capabilities.playgroundTools ?? entry.capabilities.tools },
            { label: "资源", value: entry.capabilities.resources },
            { label: "提示词", value: entry.capabilities.prompts },
          ]} />
            : <p className="mt-3 text-[13px] leading-6 text-muted">尚未读取到能力快照；成功连接后可查看工具、资源和提示词数量。</p>}
        </section>
      </div>

      <section className="panel"><SectionHeading title="来源资料" level={3} />
        <div className="mt-3 divide-y divide-border-subtle">{entry.origins.map((origin, index) => <dl key={`${origin.type}:${index}`} className="grid gap-x-5 gap-y-2 py-3 text-[13px] sm:grid-cols-[140px_minmax(0,1fr)]">
          <dt className="font-medium text-copy">{marketSourceLabel(origin.type)}</dt><dd className="space-y-1 break-all text-muted">
            {origin.repoId && <p>仓库 <span className="font-mono text-copy">{origin.repoId}</span></p>}
            {origin.subdir && <p>项目目录 <span className="font-mono text-copy">{origin.subdir}</span></p>}
            {origin.type === "repository" && <p>仓库当前提交 <span className="font-mono text-copy">{origin.commit || "尚未同步"}</span></p>}
            {origin.deploymentId && <p>部署实例 <span className="font-mono text-copy">{origin.deploymentId}</span></p>}
            {origin.type === "local" && <p>开发源码以本地文件为准，不作为容器发行版本。</p>}
            {origin.type === "external" && <p>已登记的外部 HTTP 服务。</p>}
            {origin.type === "release" && <p>原来源移除后保留的发行记录；固定提交、资料与检查结果见发行版本。</p>}
          </dd>
        </dl>)}</div>
      </section>

      {releases}
      {instances.length > 0 && <section className="panel"><SectionHeading title="部署实例与运行版本" level={3} description="实例提交和镜像摘要来自实际部署记录，与仓库当前提交分别展示。" />
        <div className="mt-3 divide-y divide-border-subtle">{instances.map((instance) => <div key={instance.id} className="space-y-3 py-4">
          <div className="flex flex-wrap items-center justify-between gap-2"><strong className="break-all font-mono text-[13px] font-medium">{instance.id}</strong><span className="text-xs text-muted">{marketStateLabel(instance.state)}</span></div>
          <dl className="grid gap-2 text-xs sm:grid-cols-[100px_minmax(0,1fr)]"><dt className="text-muted">实例提交</dt><dd className="break-all font-mono text-copy">{instance.commit || "尚未记录"}</dd><dt className="text-muted">镜像摘要</dt><dd className="break-all font-mono text-copy">{instance.imageDigest || "尚未记录"}</dd></dl>
          {instance.serviceIds.length > 0 && <p className="break-all text-xs text-muted">关联服务 · {instance.serviceIds.join("、")}</p>}
          {!instance.serviceIds.length && <p className="text-xs text-muted">该实例暂无关联服务路由，请在仓库中查看部署状态。</p>}
        </div>)}</div>
      </section>}
      {!repository && !entry.serviceIds.length && <InlineNotice>暂无关联服务路由，刷新目录后再查看运行状态。</InlineNotice>}
    </div>
  </PageBody>;
}
