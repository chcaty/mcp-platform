import { useCallback, useDeferredValue, useEffect, useMemo, useState } from "react";
import { isCancelledError, useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiError, apiErrorMessage } from "../../api";
import { useManagementScope } from "../../app/management-queries";
import type { ApiClient, RepositoryView } from "../../model";
import { repositoryKeys } from "./repository-queries";
import { useRepositoryEvents, type RepositoryEventConnection } from "./use-repository-events";

/** The sidebar and detail page share an account-scoped catalog query. */
export function useRepositoryList(api: ApiClient, enabled: boolean, active: boolean, onError: (message?: string) => void, initialRepoId?: string) {
  const scope = useManagementScope();
  const client = useQueryClient();
  const [selection, setSelectedRepoId] = useState<string | undefined>(initialRepoId);
  const [repoQuery, setRepoQuery] = useState("");
  const [connection, setConnection] = useState<RepositoryEventConnection>();
  const deferredQuery = useDeferredValue(repoQuery);
  // Keep a deep link while the first catalog loads; then derive selection from
  // current data so a removed repository cannot retain a stale detail page.
  const queryKey = repositoryKeys.list(scope);
  const queryFn = ({ signal }: { signal: AbortSignal }) => api<RepositoryView[]>("/api/repositories", { signal });
  const streamLive = enabled && active && connection?.scope === scope;
  const catalog = useQuery({ queryKey, queryFn, enabled: enabled && active, staleTime: 0,
    refetchInterval: streamLive ? false : 30_000, refetchOnWindowFocus: !streamLive });
  const blocked = catalog.error instanceof ApiError && [401, 403, 404].includes(catalog.error.status);
  const repos = useMemo(() => enabled && !blocked ? catalog.data ?? [] : [], [enabled, blocked, catalog.data]);
  const selectedRepoId = catalog.data === undefined && !blocked ? selection
    : repos.some((entry) => entry.spec.id === selection) ? selection : repos[0]?.spec.id;
  useRepositoryEvents(enabled && active && !blocked, selectedRepoId, setConnection);
  const eventsLive = streamLive && connection?.repoId === selectedRepoId;
  useEffect(() => { if (active && enabled) onError(catalog.error ? apiErrorMessage(catalog.error) : undefined); }, [active, enabled, catalog.error, onError]);
  const loadRepos = useCallback(async () => {
    if (!enabled) return;
    try { await client.fetchQuery({ queryKey: repositoryKeys.list(scope), queryFn: ({ signal }) => api<RepositoryView[]>("/api/repositories", { signal }), staleTime: 0 }); onError(undefined); }
    catch (reason) { if (!isCancelledError(reason)) onError(apiErrorMessage(reason)); }
  }, [api, client, enabled, scope, onError]);
  const filteredRepos = useMemo(() => repos.filter((entry) =>
    `${entry.spec.id} ${entry.spec.displayName ?? ""} ${entry.spec.url}`.toLowerCase().includes(deferredQuery.toLowerCase())), [deferredQuery, repos]);

  return { repos, selectedRepoId, setSelectedRepoId, repoQuery, setRepoQuery, filteredRepos, loadRepos, eventsLive };
}
