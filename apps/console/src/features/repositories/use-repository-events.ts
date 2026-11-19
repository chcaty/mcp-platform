import { useEffect } from "react";
import { useQueryClient, type QueryKey } from "@tanstack/react-query";
import { useManagementScope } from "../../app/management-queries";
import type { RepositoryChangeEvent } from "../../model";
import { repositoryKeys } from "./repository-queries";

const resources = new Set(["repositories", "runtime", "builds", "deployments"]);

function readEvent(data: string, repoId?: string): RepositoryChangeEvent | undefined {
  try {
    const raw: unknown = JSON.parse(data);
    if (!raw || typeof raw !== "object" || Array.isArray(raw)) return;
    const event = raw as Partial<RepositoryChangeEvent>;
    if (typeof event.revision !== "string" || !event.revision || event.repoId !== repoId || !Array.isArray(event.resources) || !event.resources.length) return;
    if (!event.resources.every((item) => typeof item === "string" && resources.has(item) && (repoId || item === "repositories"))) return;
    return event as RepositoryChangeEvent;
  } catch { return; }
}

export type RepositoryEventConnection = { scope: string; repoId?: string };

/** One stream serves the directory and selected repository; the owner keeps its status. */
export function useRepositoryEvents(active: boolean, repoId: string | undefined, setConnection: (connection: RepositoryEventConnection | undefined) => void, collectionKey?: QueryKey) {
  const scope = useManagementScope();
  const client = useQueryClient();
  const collection = JSON.stringify(collectionKey);

  useEffect(() => {
    setConnection(undefined);
    if (!active || typeof EventSource === "undefined") return;
    let source: EventSource | undefined;
    let stopped = false; let revoked = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let reconnectTimer: ReturnType<typeof setTimeout> | undefined;
    const pending = new Map<string, QueryKey>();
    const queue = (eventResources: readonly string[]) => {
      for (const resource of eventResources) {
        if (resource === "repositories" && collection) pending.set(collection, JSON.parse(collection) as QueryKey);
        const key = resource === "repositories" ? repositoryKeys.list(scope) : !repoId ? undefined
          : resource === "runtime" ? repositoryKeys.overview(scope, repoId) : [...repositoryKeys.all(scope, repoId), resource];
        if (key) pending.set(JSON.stringify(key), key);
      }
      if (timer) return;
      timer = setTimeout(() => {
        timer = undefined;
        const keys = [...pending.values()]; pending.clear();
        void (async () => {
          // A ready signal may race an initial GET. Cancel before invalidating
          // so an older pending read cannot consume the only resync signal.
          await Promise.all(keys.map((queryKey) => client.cancelQueries({ queryKey })));
          if (stopped || revoked || document.visibilityState === "hidden") return;
          await Promise.all(keys.map((queryKey) => client.invalidateQueries({ queryKey })));
        })().catch(() => { if (!stopped) setConnection(undefined); });
      }, 40);
    };
    const resync = () => queue(repoId ? [...resources] : ["repositories"]);
    const open = () => {
      if (stopped || revoked || source || document.visibilityState === "hidden") return;
      if (reconnectTimer) { clearTimeout(reconnectTimer); reconnectTimer = undefined; }
      const current = new EventSource(`/api/events/repositories${repoId ? `?repoId=${encodeURIComponent(repoId)}` : ""}`);
      source = current;
      let ready = false; let revision: string | undefined;
      const isCurrent = () => !stopped && !revoked && source === current;
      const unavailable = () => { if (isCurrent()) { setConnection(undefined); resync(); } };
      const reconnect = () => {
        current.close();
        source = undefined;
        reconnectTimer = setTimeout(() => { reconnectTimer = undefined; open(); }, 30_000);
      };
      const accept = (event: MessageEvent<string>, initial: boolean) => {
        if (!isCurrent()) return;
        const value = readEvent(event.data, repoId);
        if (!value || !initial && !ready) { unavailable(); reconnect(); return; }
        if (initial) { ready = true; setConnection({ scope, repoId }); }
        if (initial || value.revision !== revision) queue(value.resources);
        revision = value.revision;
      };
      current.addEventListener("ready", (event) => accept(event as MessageEvent<string>, true));
      current.addEventListener("changed", (event) => accept(event as MessageEvent<string>, false));
      current.addEventListener("unavailable", unavailable);
      current.addEventListener("access-changed", () => {
        if (!isCurrent()) return;
        revoked = true; current.close(); source = undefined; setConnection(undefined);
        if (timer) { clearTimeout(timer); timer = undefined; } pending.clear();
        void client.resetQueries({ queryKey: ["management", scope] });
      });
      current.onerror = () => {
        if (!isCurrent()) return;
        ready = false; unavailable();
        if (current.readyState === EventSource.CLOSED) reconnect();
      };
    };
    const visibility = () => {
      if (document.visibilityState === "hidden") {
        const previous = source; source = undefined; previous?.close(); setConnection(undefined);
        if (timer) { clearTimeout(timer); timer = undefined; } pending.clear();
        if (reconnectTimer) { clearTimeout(reconnectTimer); reconnectTimer = undefined; }
      } else open();
    };
    document.addEventListener("visibilitychange", visibility);
    open();
    return () => {
      stopped = true; source?.close(); if (timer) clearTimeout(timer); if (reconnectTimer) clearTimeout(reconnectTimer); pending.clear();
      document.removeEventListener("visibilitychange", visibility);
    };
  }, [active, repoId, scope, client, setConnection, collection]);
}
