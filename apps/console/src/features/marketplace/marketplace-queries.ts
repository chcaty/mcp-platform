import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../../api";
import type { MarketEntry, MarketplaceList } from "../../model";
import { marketplacePath, type MarketplaceFilters } from "./model";

export const marketplaceKeys = {
  list: (scope: string, filters: MarketplaceFilters) => ["management", scope, "marketplace", "list", filters] as const,
  detail: (scope: string, id: string) => ["management", scope, "marketplace", "entry", id] as const,
};

export function marketplaceQuery(api: ApiClient, scope: string, filters: MarketplaceFilters) {
  return queryOptions({
    queryKey: marketplaceKeys.list(scope, filters),
    queryFn: ({ signal }) => api<MarketplaceList>(marketplacePath(filters), { signal }),
    staleTime: 0,
  });
}

export function marketEntryQuery(api: ApiClient, scope: string, id: string) {
  return queryOptions({
    queryKey: marketplaceKeys.detail(scope, id),
    queryFn: ({ signal }) => api<MarketEntry>(`/api/marketplace/${encodeURIComponent(id)}`, { signal }),
    enabled: Boolean(id),
    staleTime: 0,
  });
}
