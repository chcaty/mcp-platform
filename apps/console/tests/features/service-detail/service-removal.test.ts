// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ApiClient } from "../../../src/model";
import { useServiceRemoval } from "../../../src/features/service-detail/service-removal";
import { managementQueries } from "../../helpers/management-queries";

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); });

describe("service removal ownership", () => {
  it("refreshes provenance before confirmation and never remembers destructive storage purge", async () => {
    let removal!: ReturnType<typeof useServiceRemoval>;
    const paths: string[] = [];
    const api = vi.fn(async (path: string, options?: RequestInit) => {
      paths.push(path);
      return options?.method === "DELETE" ? {} : { id: "one", origin: "deployment", owners: ["deployment"], running: true };
    }) as unknown as ApiClient;
    const removed = vi.fn(async () => {});
    function Probe() { removal = useServiceRemoval(api, "one", removed); return null; }
    await act(async () => root.render(managementQueries(React.createElement(Probe))));
    await act(async () => removal.request());
    expect(paths.filter((path) => path.endsWith("/origin"))).toHaveLength(2);
    expect(removal.armed).toBe(true);
    await act(async () => removal.setPurgeStorage(true));
    await act(async () => removal.cancel());
    await act(async () => removal.request());
    expect(removal.purgeStorage).toBe(false);
    await act(async () => { await removal.confirm(); });
    expect(paths.at(-1)).toBe("/api/servers/one");
    expect(removed).toHaveBeenCalledWith("one");
    const count = paths.length;
    await act(async () => { await removal.confirm(); });
    expect(paths).toHaveLength(count);
  });

  it("reports failed instance cleanup before the removed service leaves the page", async () => {
    let removal!: ReturnType<typeof useServiceRemoval>;
    const events: string[] = [];
    const api = vi.fn(async (_path: string, options?: RequestInit) => options?.method === "DELETE"
      ? { error: "driver unavailable" }
      : { id: "one", origin: "deployment", owners: ["deployment"], running: true }) as unknown as ApiClient;
    const removed = vi.fn(async (id: string) => { events.push(id); });
    const onError = vi.fn((message?: string) => { events.push(message ?? ""); });
    function Probe() { removal = useServiceRemoval(api, "one", removed, onError); return null; }
    await act(async () => root.render(managementQueries(React.createElement(Probe))));
    await act(async () => removal.request());
    await act(async () => { await removal.confirm(); });
    expect(events[0]).toContain("driver unavailable");
    expect(events[1]).toBe("one");
    expect(removal.armed).toBe(false);
    expect(removal.purgeStorage).toBe(false);
  });
});
