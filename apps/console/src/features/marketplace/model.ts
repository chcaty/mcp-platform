import type { MarketEntry } from "../../model";
import type { ServiceTab } from "../../app/navigation/console-location";

export type MarketService = NonNullable<MarketEntry["services"]>[number];
export type UsageAction = { label: string; tab: ServiceTab };

/** Legacy responses identify routes but cannot attribute capability counts to them. */
export function marketServices(entry: MarketEntry): MarketService[] {
  return entry.services ?? entry.serviceIds.map((id) => ({ id, observedState: "discovered", capabilities: { known: false, tools: 0, resources: 0, prompts: 0 } }));
}

export function serviceUsageActions(service: MarketService): UsageAction[] {
  if (service.observedState !== "connected" || !service.capabilities.known) return [];
  const actions: UsageAction[] = [];
  if ((service.capabilities.apps ?? 0) > 0) actions.push({ label: "打开 App", tab: "app" });
  if ((service.capabilities.playgroundTools ?? 0) > 0) actions.push({ label: "使用工具", tab: "tools" });
  if (actions.length === 0 && service.capabilities.resources > 0) actions.push({ label: "查看资源", tab: "resources" });
  if (actions.length === 0 && service.capabilities.prompts > 0) actions.push({ label: "使用提示词", tab: "prompts" });
  return actions;
}

export function primaryUsageAction(entry: MarketEntry): { service: MarketService; action: UsageAction } | undefined {
  const services = marketServices(entry);
  if (services.length !== 1) return;
  const service = services[0]!;
  const action = serviceUsageActions(service)[0];
  return action ? { service, action } : undefined;
}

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
  repository: "Git 仓库", local: "本地源码", external: "外部 HTTP", deployment: "平台实例", release: "历史来源", unknown: "未关联来源",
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
  const historicalRepositories = entry.origins.filter((origin) => origin.type === "release" && origin.repoId).map((origin) => origin.repoId!);
  if (historicalRepositories.length) return `历史来源 · ${[...new Set(historicalRepositories)].join("、")}`;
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
