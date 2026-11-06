// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ApiClient } from "../../../src/api";
import type { ServiceCatalogEntry } from "../../../src/model";
import { useServiceInventory } from "../../../src/features/service-catalog/inventory";

let root: Root;
let host: HTMLDivElement;

beforeEach(() => {
  vi.useFakeTimers();
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.useRealTimers();
});

describe("service inventory", () => {
  it("keeps a successful mode read without accepting a partial failed inventory", async () => {
    let inventory!: ReturnType<typeof useServiceInventory>;
    let rejectCatalog!: (reason: Error) => void;
    const catalog = new Promise<ServiceCatalogEntry[]>((_resolve, reject) => { rejectCatalog = reject; });
    const api = (async <T,>(path: string): Promise<T> => {
      if (path === "/api/settings/mode") return { capabilities: { repositories: true } } as T;
      if (path === "/api/service-catalog") return catalog as Promise<T>;
      return [{ id: "partial-server" }] as T;
    }) as ApiClient;
    function Probe() { inventory = useServiceInventory(api, false); return null; }
    await act(async () => root.render(React.createElement(Probe)));
    expect(inventory.platformMode?.capabilities.repositories).toBe(true);
    expect(inventory.connecting).toBe(true);
    await act(async () => rejectCatalog(new Error("catalog unavailable")));
    expect(inventory.servers).toEqual([]);
    expect(inventory.catalogEntries).toEqual([]);
    expect(inventory.connectionError).toBe("catalog unavailable");
    expect(inventory.connecting).toBe(false);
  });
  it("selects a deep-linked catalog service instead of the first result", async () => {
    let inventory!: ReturnType<typeof useServiceInventory>;
    const api = (async <T,>(path: string): Promise<T> => {
      if (path === "/api/settings/mode") return { capabilities: { repositories: true } } as T;
      if (path === "/api/service-catalog") return [{ id: "first" }, { id: "linked" }] as T;
      return [] as T;
    }) as ApiClient;
    function Probe() { inventory = useServiceInventory(api, true, "linked"); return null; }
    await act(async () => root.render(React.createElement(Probe)));
    expect(inventory.selectedId).toBe("linked");
  });
  it("shows each new service without reloading mode or replacing the selection", async () => {
    let catalog = [{ id: "first" }] as ServiceCatalogEntry[];
    let inventory: ReturnType<typeof useServiceInventory>;
    const calls: string[] = [];
    const api = (async <T,>(path: string): Promise<T> => {
      calls.push(path);
      if (path === "/api/settings/mode") return { capabilities: { repositories: true } } as T;
      if (path === "/api/service-catalog") return structuredClone(catalog) as T;
      return [] as T;
    }) as ApiClient;
    function Probe() {
      inventory = useServiceInventory(api, true);
      return React.createElement("div", null, inventory.selectedId);
    }

    await act(async () => root.render(React.createElement(Probe)));
    expect(host.textContent).toBe("first");
    expect(calls).toEqual(["/api/servers", "/api/settings/mode", "/api/service-catalog"]);

    catalog = [...catalog, { id: "second" } as ServiceCatalogEntry];
    await act(async () => { await vi.advanceTimersByTimeAsync(5_000); });
    expect(inventory!.catalogEntries.map((entry) => entry.id)).toEqual(["first", "second"]);
    expect(inventory!.selectedId).toBe("first");
    expect(calls.slice(3)).toEqual(["/api/servers", "/api/service-catalog"]);
  });
  it("keeps an explicit service selection until incremental discovery finds it", async () => {
    let catalog = [{ id: "other" }];
    const api = vi.fn(async (path: string) => path === "/api/settings/mode" ? { mode: "local" } : path === "/api/service-catalog" ? catalog : []);
    let inventory!: ReturnType<typeof useServiceInventory>;
    function Probe() { inventory = useServiceInventory(api as ApiClient, true, "late"); return null; }
    await act(async () => root.render(React.createElement(Probe)));
    expect(inventory.selectedId).toBe("late");
    catalog = [...catalog, { id: "late" }];
    await act(async () => { await vi.advanceTimersByTimeAsync(5_000); });
    expect(inventory.catalogEntries.map((item) => item.id)).toContain(inventory.selectedId);
    expect(inventory.selectedId).toBe("late");
  });
});
