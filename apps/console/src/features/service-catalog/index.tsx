import { Boxes, Cable, Clock3, GitBranch, HardDrive, Server, Settings } from "lucide-react";
import type { ServiceCatalogEntry, ServiceCatalogOrigin } from "../../model";
import { cx } from "../../lib/classnames";
import { Button } from "../../components/button";
import { InlineNotice } from "../../components/inline-notice";
import { SectionHeading } from "../../components/section-heading";
import { MetricStrip } from "../../components/metric-strip";
import { CATALOG_OBSERVED_LABEL, CATALOG_ORIGIN_LABEL, catalogOriginDetail, catalogStatusTone } from "./model";

function OriginIcon({ type }: { type: ServiceCatalogOrigin["type"] }) {
  if (type === "repository") return <GitBranch size={16} />;
  if (type === "deployment") return <Boxes size={16} />;
  if (type === "local") return <HardDrive size={16} />;
  if (type === "external") return <Cable size={16} />;
  return <Server size={16} />;
}

export function ServiceCatalogDetail({ entry, canManage, onOpenRepository, onOpenSettings }: {
  entry: ServiceCatalogEntry;
  canManage: boolean;
  onOpenRepository: (id: string) => void;
  onOpenSettings: () => void;
}) {
  const repository = entry.origins.find((origin): origin is Extract<ServiceCatalogOrigin, { type: "repository" }> => origin.type === "repository");
  const desiredLabel = { cataloged: "已收录，尚未部署", enabled: "已启用", disabled: "已停用" } as const;
  return <article className="panel min-h-0 overflow-auto">
    <div className="flex items-start justify-between gap-4 max-sm:flex-col">
      <div className="min-w-0"><div className="flex items-center gap-2"><span className={cx("size-2 rounded-full", catalogStatusTone(entry))} /><span className="text-xs font-medium text-copy">{entry.conflicts.length ? "来源冲突" : CATALOG_OBSERVED_LABEL[entry.observedState]}</span></div><h2 className="mt-2 text-base font-semibold">服务状态</h2><code className="mt-1 block truncate font-mono text-xs text-muted">{entry.id}</code></div>
      <div className="flex flex-none gap-2">{repository ? <Button variant="primary" onClick={() => onOpenRepository(repository.repoId)}><GitBranch size={15} />查看仓库</Button> : canManage ? <Button onClick={onOpenSettings}><Settings size={15} />管理来源</Button> : null}</div>
    </div>

    {entry.conflicts.length > 0 && <InlineNotice className="mt-5" tone="warning">{entry.conflicts.map((message) => <p key={message}>{message}</p>)}</InlineNotice>}
    {entry.error && <InlineNotice className="mt-5" tone="danger">{entry.error}</InlineNotice>}

    <dl className="mt-5 grid gap-3 sm:grid-cols-3">
      <div className="rounded-ui bg-surface-subtle px-4 py-3"><dt className="text-xs text-muted">配置状态</dt><dd className="mt-1 text-sm font-medium">{desiredLabel[entry.desiredState]}</dd></div>
      <div className="rounded-ui bg-surface-subtle px-4 py-3"><dt className="text-xs text-muted">运行状态</dt><dd className="mt-1 text-sm font-medium">{CATALOG_OBSERVED_LABEL[entry.observedState]}</dd></div>
      <div className="rounded-ui bg-surface-subtle px-4 py-3"><dt className="text-xs text-muted">最近连接</dt><dd className="mt-1 text-sm font-medium">{entry.lastConnectedAt ? new Date(entry.lastConnectedAt).toLocaleString("zh-CN") : "尚未连接"}</dd></div>
    </dl>

    <div className="mt-6 grid grid-cols-2 items-start gap-6 max-lg:grid-cols-1">
      <section><SectionHeading level={3} title="来源记录" /><div className="mt-2 divide-y divide-border-subtle">{entry.origins.map((origin, index) => <div key={`${origin.type}:${index}`} className="flex min-w-0 items-start gap-3 py-3"><span className="mt-0.5 text-copy"><OriginIcon type={origin.type} /></span><span className="min-w-0 flex-1"><strong className="block text-sm font-medium">{CATALOG_ORIGIN_LABEL[origin.type]}</strong><span className="mt-0.5 block break-all font-mono text-xs leading-5 text-muted">{catalogOriginDetail(origin)}</span></span></div>)}</div></section>
      <section><SectionHeading level={3} title="最近能力快照" aside={entry.capabilities && <span className="flex items-center gap-1 text-xs text-muted"><Clock3 size={13} />{new Date(entry.capabilities.capturedAt).toLocaleString("zh-CN")}</span>} />{entry.capabilities ? <MetricStrip className="mt-3 py-3" label="服务能力快照" items={[
        { label: "工具", value: entry.capabilities.tools.length, valueClassName: "text-lg tabular-nums text-ink" },
        { label: "资源", value: entry.capabilities.resources.length, valueClassName: "text-lg tabular-nums text-ink" },
        { label: "提示词", value: entry.capabilities.prompts.length, valueClassName: "text-lg tabular-nums text-ink" },
      ]} /> : <p className="mt-2 text-[13px] leading-5 text-muted">服务成功连接后会保留能力数量，暂时无法连接时仍可查看。</p>}</section>
    </div>
  </article>;
}
