import { useCallback, useEffect, useMemo, useState } from "react";
import type { ApiClient } from "../../api";
import type { PlatformMode, ServerSnapshot, ServiceCatalogEntry } from "../../model";
import { retainUnchangedEntries, retainUnchangedValue } from "../../lib/polling-state";
import { createSelectionRequests } from "../../lib/selection-requests";

/** Owns the live service list, catalog and selection used across Console pages. */
export function useServiceInventory(api: ApiClient, viewingServices: boolean, initialSelectedId?: string) {
  const [platformMode, setPlatformMode] = useState<PlatformMode>();
  const [servers, setServers] = useState<ServerSnapshot[]>([]);
  const [catalogEntries, setCatalogEntries] = useState<ServiceCatalogEntry[]>([]);
  const [selectedId, setSelectedId] = useState<string | undefined>(initialSelectedId);
  const [connecting, setConnecting] = useState(true);
  const [connectionError, setConnectionError] = useState<string>();
  const requests = useMemo(createSelectionRequests, []);

  const acceptInventory = useCallback((list: ServerSnapshot[], catalog: ServiceCatalogEntry[]) => {
    setServers((previous) => retainUnchangedEntries(previous, list));
    setCatalogEntries((previous) => retainUnchangedEntries(previous, catalog));
    setSelectedId((current) => list.some((item) => item.id === current) || catalog.some((item) => item.id === current)
      ? current : list[0]?.id ?? catalog[0]?.id);
  }, []);

  // User initiated refresh also reads capabilities. Routine discovery polling
  // only reads inventory: mode does not change when a local MCP is added.
  const connect = useCallback(async () => {
    const current = requests.begin();
    setConnecting(true);
    setConnectionError(undefined);
    try {
      const [list, mode, catalog] = await Promise.allSettled([
        api<ServerSnapshot[]>("/api/servers"),
        api<PlatformMode>("/api/settings/mode").then((mode) => {
          if (current()) setPlatformMode((previous) => retainUnchangedValue(previous, mode));
        }),
        api<ServiceCatalogEntry[]>("/api/service-catalog"),
      ]);
      if (!current()) return;
      // The mode remains useful when a directory read fails. Servers and the
      // catalog, however, must be accepted together as one inventory snapshot.
      if (list.status === "fulfilled" && catalog.status === "fulfilled") acceptInventory(list.value, catalog.value);
      const failed = [list, mode, catalog].find((result) => result.status === "rejected");
      if (failed) throw failed.reason;
    } catch (reason) {
      if (current()) setConnectionError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      if (current()) setConnecting(false);
    }
  }, [acceptInventory, api, requests]);

  useEffect(() => {
    void connect();
    return () => requests.invalidate();
  }, [connect, requests]);

  useEffect(() => {
    if (!viewingServices || !platformMode || connecting) return;
    let active = true;
    let polling = false;
    const timer = window.setInterval(() => {
      if (!active || polling || document.visibilityState !== "visible") return;
      polling = true;
      const current = requests.begin();
      void Promise.all([
        api<ServerSnapshot[]>("/api/servers"),
        api<ServiceCatalogEntry[]>("/api/service-catalog"),
      ]).then(([list, catalog]) => {
        if (active && current()) acceptInventory(list, catalog);
      }).catch(() => {
        // Retain the last visible inventory; an explicit refresh reports errors.
      }).finally(() => { polling = false; });
    }, 5_000);
    return () => { active = false; window.clearInterval(timer); };
  }, [acceptInventory, api, connecting, platformMode, requests, viewingServices]);

  return { platformMode, servers, catalogEntries, selectedId, setSelectedId, connecting, connectionError, connect };
}
