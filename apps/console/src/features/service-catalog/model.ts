import type { ServiceCatalogEntry, ServiceCatalogOrigin } from "../../model";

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
