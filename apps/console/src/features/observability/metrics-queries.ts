import { keepPreviousData, queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../../api";
import { metricsPath, type MetricFilters, type ToolMetricsView } from "./model";

/** A filter change keeps the previous view visible until its replacement arrives. */
export function toolMetricsQuery(api: ApiClient, scope: string, filters: MetricFilters, paused: boolean) {
  return queryOptions({
    queryKey: ["management", scope, "tool-metrics", filters] as const,
    queryFn: async ({ signal }) => {
      const value = await api<ToolMetricsView>(metricsPath(filters), { signal });
      if (!value || !value.summary || !value.cumulative || !value.coverage || !value.options || !Array.isArray(value.nodes)
        || !Array.isArray(value.calls) || !Array.isArray(value.series) || !Array.isArray(value.recent)
        || !Array.isArray(value.options.nodes) || !Array.isArray(value.options.servers) || !Array.isArray(value.options.tools)
        || ![15, 30, 60].includes(value.windowMinutes) || !Number.isFinite(value.generatedAt)) {
        throw new Error("Manager 尚未提供聚合调用指标，请更新并重启 Manager。");
      }
      return value;
    },
    placeholderData: keepPreviousData,
    refetchInterval: paused ? false as const : 10_000,
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: !paused,
    refetchOnReconnect: !paused,
  });
}
