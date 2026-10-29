import type { MarketEntry } from "../../model";

export const MARKET_PAGE_SIZE = 24;

export type MarketplaceFilters = { query: string; category: string; source: string; page: number };
export const defaultMarketplaceFilters: MarketplaceFilters = { query: "", category: "", source: "", page: 0 };

export function marketplacePath(filters: MarketplaceFilters): string {
  const params = new URLSearchParams({ offset: String(filters.page * MARKET_PAGE_SIZE), limit: String(MARKET_PAGE_SIZE) });
  if (filters.query.trim()) params.set("q", filters.query.trim());
  if (filters.category) params.set("category", filters.category);
  if (filters.source) params.set("source", filters.source);
  return `/api/marketplace?${params}`;
}

const sourceLabels: Record<string, string> = {
  repository: "Git 仓库", local: "本地源码", external: "外部 HTTP", deployment: "平台实例", release: "发行记录", unknown: "未关联来源",
};
const stateLabels: Record<string, string> = {
  discovered: "已收录", starting: "启动中", connected: "已连接", degraded: "运行降级", error: "异常", disabled: "已停用", stopped: "已停止",
  healthy: "运行正常", unhealthy: "健康检查异常",
};

export const marketSourceLabel = (type: string) => sourceLabels[type] ?? type;
export const marketStateLabel = (state: string) => stateLabels[state] ?? state;

export function marketSourceSummary(entry: MarketEntry): string {
  const repositories = entry.origins.filter((origin) => origin.type === "repository" && origin.repoId).map((origin) => origin.repoId!);
  if (repositories.length) return `Git 仓库 · ${[...new Set(repositories)].join("、")}`;
  const releasedRepositories = entry.origins.filter((origin) => origin.type === "release" && origin.repoId).map((origin) => origin.repoId!);
  if (releasedRepositories.length) return `发行记录 · ${[...new Set(releasedRepositories)].join("、")}`;
  return [...new Set(entry.origins.map((origin) => marketSourceLabel(origin.type)))].join(" · ") || "未关联来源";
}

export function marketStatusLabel(entry: MarketEntry): string {
  return entry.conflicts.length ? "来源冲突" : marketStateLabel(entry.observedState);
}

export function marketStatusTone(entry: MarketEntry): string {
  if (entry.conflicts.length || entry.observedState === "error") return "bg-danger";
  if (entry.observedState === "connected") return "bg-success";
  if (["starting", "degraded"].includes(entry.observedState)) return "bg-warning";
  return "bg-disabled";
}

/** Metadata is untrusted even when it arrived through a validated Manager. */
export function documentationHref(value: string | undefined): string | undefined {
  if (!value) return;
  try {
    const url = new URL(value);
    if (["http:", "https:"].includes(url.protocol) && !url.username && !url.password) return url.href;
  } catch { /* Invalid links stay plain, unavailable metadata. */ }
}
