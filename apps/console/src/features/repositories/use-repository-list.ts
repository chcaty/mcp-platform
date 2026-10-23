import { useCallback, useDeferredValue, useEffect, useMemo, useState } from "react";
import type { ApiClient, RepositoryView } from "../../model";
import { retainUnchangedValue } from "../../lib/polling-state";
import { createSelectionRequests } from "../../lib/selection-requests";

/** The sidebar and detail page share one repository snapshot and selection. */
export function useRepositoryList(api: ApiClient, enabled: boolean, active: boolean, onError: (message?: string) => void) {
  const [repos, setRepos] = useState<RepositoryView[]>([]);
  const [selectedRepoId, setSelectedRepoId] = useState<string>();
  const [repoQuery, setRepoQuery] = useState("");
  const requests = useMemo(createSelectionRequests, []);
  const deferredQuery = useDeferredValue(repoQuery);

  const loadRepos = useCallback(async () => {
    const current = requests.begin();
    if (!enabled) {
      setRepos([]);
      setSelectedRepoId(undefined);
      return;
    }
    try {
      const list = await api<RepositoryView[]>("/api/repositories");
      if (!current()) return;
      setRepos((previous) => retainUnchangedValue(previous, list));
      setSelectedRepoId((selected) => list.some((entry) => entry.spec.id === selected) ? selected : list[0]?.spec.id);
      onError(undefined);
    } catch (reason) {
      if (current()) onError(reason instanceof Error ? reason.message : String(reason));
    }
  }, [api, enabled, onError, requests]);

  // Writes in settings, the API, or another tab can change this list while hidden.
  useEffect(() => {
    if (active || !enabled) void loadRepos();
    return () => requests.invalidate();
  }, [active, enabled, loadRepos, requests]);

  useEffect(() => {
    if (!active || !enabled) return;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void loadRepos();
    }, 30_000);
    return () => window.clearInterval(timer);
  }, [active, enabled, loadRepos]);

  const filteredRepos = useMemo(() => repos.filter((entry) =>
    `${entry.spec.id} ${entry.spec.displayName ?? ""} ${entry.spec.url}`.toLowerCase().includes(deferredQuery.toLowerCase())), [deferredQuery, repos]);

  return { repos, selectedRepoId, setSelectedRepoId, repoQuery, setRepoQuery, filteredRepos, loadRepos };
}
