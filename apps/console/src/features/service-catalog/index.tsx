import { AlertTriangle, Boxes, Cable, CircleAlert, Clock3, GitBranch, HardDrive, Server, Settings } from "lucide-react";
import type { ServiceCatalogEntry, ServiceCatalogOrigin } from "../../model";
import { cx } from "../../components/common";

export const CATALOG_OBSERVED_LABEL: Record<ServiceCatalogEntry["observedState"], string> = {
  discovered: "已发现", starting: "启动中", connected: "已连接", degraded: "等待连接",
  error: "异常", disabled: "已停用", stopped: "已停止",
};

export const CATALOG_ORIGIN_LABEL: Record<ServiceCatalogOrigin["type"], string> = {
  repository: "Git 仓库", deployment: "平台托管", local: "本地源码",
  external: "外部接入", registry: "MCP Registry", unknown: "未知来源",
};

export function catalogStatusTone(entry: ServiceCatalogEntry) {
  if (entry.conflicts.length || entry.observedState === "error") return "bg-danger";
  if (entry.observedState === "connected") return "bg-success";
  if (entry.observedState === "starting" || entry.observedState === "degraded") return "bg-warning";
  return "bg-disabled";
}

export function catalogOriginDetail(origin: ServiceCatalogOrigin): string {
  switch (origin.type) {
    case "repository": return `${origin.repoId} · ${origin.subdir || "."}${origin.commit ? ` · ${origin.commit.slice(0, 8)}` : ""}`;
    case "deployment": return `${origin.deploymentId} · ${origin.image}`;
    case "local": return origin.manifestPath ?? origin.directory ?? "本地自动发现";
    case "external": return `${origin.transport.toUpperCase()} · ${origin.target}`;
    case "registry": return `${origin.serverName}${origin.version ? ` · ${origin.version}` : ""}`;
    case "unknown": return "运行时发现，尚未关联配置来源";
  }
}

/**
 * Why a catalog entry cannot be deleted from the Console, if it cannot.
 *
 * `undefined` means the platform owns the entry (a deployment record, a config
 * registration or a leftover with no source) and it can be removed through
 * `DELETE /api/servers/:id`. Local-source projects and repository-only
 * declarations are deliberately not deletable here: the source watcher or the
 * next repository sync would recreate them, so the Console points at the file
 * that owns the declaration instead of offering a delete that cannot stick.
 */
export function catalogDeletionGuidance(entry: ServiceCatalogEntry): { title: string; detail: string } | undefined {
  const local = entry.origins.find((origin) => origin.type === "local");
  if (local) return {
    title: "由本地源码托管，无法在这里删除",
    detail: `该服务来自 ${local.manifestPath ?? local.directory ?? "mcp-services 目录"}。请修改或删除对应的 mcp.yaml；只删除注册会在下次扫描时重新出现。`,
  };
  const deletable = entry.origins.some((origin) =>
    origin.type === "deployment" || origin.type === "external" || origin.type === "unknown");
  const repository = entry.origins.find((origin) => origin.type === "repository");
  if (!deletable && repository) return {
    title: "仅来自 Git 仓库声明，无法在这里删除",
    detail: `该服务只由仓库 ${repository.repoId} 的 mcp.yaml 声明（${repository.subdir || "."}），尚未部署。请在仓库中移除该声明，或删除整个仓库。`,
  };
  return undefined;
}

function OriginIcon({ type }: { type: ServiceCatalogOrigin["type"] }) {
  if (type === "repository") return <GitBranch size={16} />;
  if (type === "deployment") return <Boxes size={16} />;
  if (type === "local") return <HardDrive size={16} />;
  if (type === "external") return <Cable size={16} />;
  return <Server size={16} />;
}

export function ServiceCatalogDetail({ entry, onOpenRepository, onOpenSettings }: {
  entry: ServiceCatalogEntry;
  onOpenRepository: (id: string) => void;
  onOpenSettings: () => void;
}) {
  const repository = entry.origins.find((origin): origin is Extract<ServiceCatalogOrigin, { type: "repository" }> => origin.type === "repository");
  const desiredLabel = { cataloged: "已收录，尚未部署", enabled: "已启用", disabled: "已停用" } as const;
  return <article className="min-h-0 overflow-auto rounded-card border border-border bg-surface p-6 shadow-card max-sm:p-4">
    <div className="flex items-start justify-between gap-4 max-sm:flex-col">
      <div className="min-w-0"><div className="flex items-center gap-2"><span className={cx("size-2 rounded-full", catalogStatusTone(entry))} /><span className="text-xs font-medium text-copy">{entry.conflicts.length ? "来源冲突" : CATALOG_OBSERVED_LABEL[entry.observedState]}</span></div><h2 className="mt-2 truncate text-lg font-semibold">{entry.displayName}</h2><code className="mt-1 block truncate font-mono text-xs text-muted">{entry.id}</code></div>
      <div className="flex flex-none gap-2">{repository ? <button className="primary-button" onClick={() => onOpenRepository(repository.repoId)}><GitBranch size={15} />查看仓库</button> : <button className="secondary-button" onClick={onOpenSettings}><Settings size={15} />管理来源</button>}</div>
    </div>

    {(entry.error || entry.conflicts.length > 0) && <div className={cx("mt-5 rounded-ui border px-4 py-3 text-[13px]", entry.conflicts.length ? "border-warning-border bg-warning-soft text-warning" : "border-danger-border bg-danger-soft text-danger")}>{entry.conflicts.map((message) => <p key={message} className="flex items-start gap-2"><AlertTriangle className="mt-0.5 flex-none" size={15} />{message}</p>)}{entry.error && <p className="flex items-start gap-2"><CircleAlert className="mt-0.5 flex-none" size={15} />{entry.error}</p>}</div>}

    <dl className="mt-5 grid grid-cols-3 gap-3 max-md:grid-cols-1">
      <div className="rounded-ui bg-surface-subtle px-4 py-3"><dt className="text-xs text-muted">配置状态</dt><dd className="mt-1 text-[13px] font-medium">{desiredLabel[entry.desiredState]}</dd></div>
      <div className="rounded-ui bg-surface-subtle px-4 py-3"><dt className="text-xs text-muted">运行状态</dt><dd className="mt-1 text-[13px] font-medium">{CATALOG_OBSERVED_LABEL[entry.observedState]}</dd></div>
      <div className="rounded-ui bg-surface-subtle px-4 py-3"><dt className="text-xs text-muted">最近连接</dt><dd className="mt-1 text-[13px] font-medium">{entry.lastConnectedAt ? new Date(entry.lastConnectedAt).toLocaleString("zh-CN") : "尚未连接"}</dd></div>
    </dl>

    <div className="mt-6 grid grid-cols-2 items-start gap-4 max-lg:grid-cols-1">
      <section><h3 className="text-[13px] font-semibold">来源记录</h3><div className="mt-2 divide-y divide-border-subtle rounded-ui border border-border-subtle">{entry.origins.map((origin, index) => <div key={`${origin.type}:${index}`} className="flex min-w-0 items-start gap-3 px-4 py-3"><span className="mt-0.5 text-copy"><OriginIcon type={origin.type} /></span><span className="min-w-0 flex-1"><strong className="block text-[13px] font-medium">{CATALOG_ORIGIN_LABEL[origin.type]}</strong><span className="mt-0.5 block break-all font-mono text-xs leading-5 text-muted">{catalogOriginDetail(origin)}</span></span></div>)}</div></section>
      <section><div className="flex items-center justify-between"><h3 className="text-[13px] font-semibold">最近能力快照</h3>{entry.capabilities && <span className="flex items-center gap-1 text-xs text-muted"><Clock3 size={13} />{new Date(entry.capabilities.capturedAt).toLocaleString("zh-CN")}</span>}</div>{entry.capabilities ? <div className="mt-2 grid grid-cols-3 gap-2">{[["工具", entry.capabilities.tools.length], ["资源", entry.capabilities.resources.length], ["提示词", entry.capabilities.prompts.length]].map(([label, value]) => <div key={label} className="rounded-ui border border-border-subtle px-3 py-3 text-center"><strong className="block text-base tabular-nums">{value}</strong><span className="text-xs text-muted">{label}</span></div>)}</div> : <p className="mt-2 rounded-ui bg-surface-subtle px-4 py-3 text-[13px] leading-5 text-muted">服务成功连接后会保留能力数量，暂时无法连接时仍可查看。</p>}</section>
    </div>
  </article>;
}
