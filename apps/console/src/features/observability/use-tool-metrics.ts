import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ApiError, apiErrorMessage, type ApiClient } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import { defaultMetricFilters, type MetricFilters } from "./model";
import { toolMetricsQuery } from "./metrics-queries";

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
    showingPrevious: query.isPlaceholderData,
    refresh: () => query.refetch(),
  };
}
