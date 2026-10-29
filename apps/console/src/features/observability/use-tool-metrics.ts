import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ApiError, apiErrorMessage, type ApiClient } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import { defaultMetricFilters, metricsPath, type MetricFilters, type ToolMetricsView } from "./model";

export function toolMetricsQuery(api: ApiClient, scope: string, filters: MetricFilters, paused: boolean) {
  return {
    queryKey: ["tool-metrics", scope, filters] as const,
    queryFn: async ({ signal }: { signal: AbortSignal }) => {
      const value = await api<ToolMetricsView>(metricsPath(filters), { signal });
      if (!value || !value.summary || !value.cumulative || !value.coverage || !value.options || !Array.isArray(value.nodes)
        || !Array.isArray(value.calls) || !Array.isArray(value.series) || !Array.isArray(value.recent)
        || !Array.isArray(value.options.nodes) || !Array.isArray(value.options.servers) || !Array.isArray(value.options.tools)
        || ![15, 30, 60].includes(value.windowMinutes) || !Number.isFinite(value.generatedAt)) {
        throw new Error("Manager 尚未提供聚合调用指标，请更新并重启 Manager。");
      }
      return value;
    },
    refetchInterval: paused ? false as const : 10_000,
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: !paused,
  };
}

export function useToolMetrics(api: ApiClient) {
  const scope = useManagementScope();
  const [filters, setFilters] = useState<MetricFilters>(defaultMetricFilters);
  const [paused, setPaused] = useState(false);
  const query = useQuery(toolMetricsQuery(api, scope, filters, paused));
  const denied = query.error instanceof ApiError && [401, 403].includes(query.error.status);
  return {
    filters, setFilters, paused, setPaused,
    snapshot: denied ? undefined : query.data,
    error: query.error ? apiErrorMessage(query.error) : undefined,
    loading: query.isPending,
    refreshing: query.isFetching,
    refresh: () => query.refetch(),
    reset: () => setFilters(defaultMetricFilters),
  };
}
