import { queryOptions } from "@tanstack/react-query";
import type { ApiClient } from "../../api";
import type { MarketReleaseList } from "../../model";

export const RELEASE_PAGE_SIZE = 24;
export const releaseKeys = {
  entry: (scope: string, entryId: string) => ["management", scope, "marketplace", "entry", entryId, "releases"] as const,
  list: (scope: string, entryId: string, page: number) => [...releaseKeys.entry(scope, entryId), page] as const,
};

export const releaseBasePath = (entryId: string) => `/api/marketplace/${encodeURIComponent(entryId)}`;

export function releasesQuery(api: ApiClient, scope: string, entryId: string, page: number) {
  return queryOptions({
    queryKey: releaseKeys.list(scope, entryId, page),
    queryFn: ({ signal }) => api<MarketReleaseList>(`${releaseBasePath(entryId)}/releases?offset=${page * RELEASE_PAGE_SIZE}&limit=${RELEASE_PAGE_SIZE}`, { signal }),
    enabled: Boolean(entryId),
    staleTime: 0,
  });
}
