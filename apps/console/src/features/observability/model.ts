import type { components } from "../../generated/manager-api";

export type ToolMetricsView = components["schemas"]["ToolMetricsView"];
export type ToolMetricAggregate = ToolMetricsView["series"][number];
export type ToolMetricMinute = ToolMetricsView["recent"][number];
export type ToolMetricCall = ToolMetricsView["calls"][number];
export type ToolMetricNode = ToolMetricsView["nodes"][number];
export type WindowMinutes = "15" | "30" | "60";
export type CallStatus = "all" | "success" | "error";
export type MinimumDuration = "0" | "1000" | "5000" | "10000";

export type MetricFilters = {
  windowMinutes: WindowMinutes;
  serverId: string;
  tool: string;
  nodeId: string;
  status: CallStatus;
  minDurationMs: MinimumDuration;
};
export const defaultMetricFilters: MetricFilters = {
  windowMinutes: "60", serverId: "", tool: "", nodeId: "", status: "all", minDurationMs: "0",
};

export function metricsPath(filters: MetricFilters): string {
  const query = new URLSearchParams({ windowMinutes: filters.windowMinutes });
  for (const name of ["serverId", "tool", "nodeId"] as const) if (filters[name]) query.set(name, filters[name]);
  if (filters.status !== "all") query.set("status", filters.status);
  if (filters.minDurationMs !== "0") query.set("minDurationMs", filters.minDurationMs);
  return `/api/settings/tool-metrics?${query}`;
}

export const number = new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 1 });
const duration = new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 1 });
export function formatDuration(milliseconds: number): string {
  return milliseconds < 1_000 ? `${duration.format(milliseconds)} ms` : `${duration.format(milliseconds / 1_000)} s`;
}
export function formatRate(value: number): string { return `${(value * 100).toFixed(1)}%`; }
export const shortTime = new Intl.DateTimeFormat("zh-CN", { hour: "2-digit", minute: "2-digit", second: "2-digit" });
