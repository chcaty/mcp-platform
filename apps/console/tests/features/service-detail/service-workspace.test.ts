// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ReadResourceResult } from "@modelcontextprotocol/client";
import type { ApiClient, ServerSnapshot } from "../../../src/model";
import { useServiceWorkspace } from "../../../src/features/service-detail/use-service-workspace";
import { managementQueries } from "../../helpers/management-queries";

const server = (id: string): ServerSnapshot => ({
  id, status: "connected", config: { displayName: id, transport: "http", enabled: true, expose: true },
  tools: [{ name: "app", inputSchema: { type: "object" }, _meta: { ui: { resourceUri: "ui://app" } } }], resources: [], prompts: [],
});
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => { resolve = done; });
  return { promise, resolve };
}
const resource = (text: string): ReadResourceResult => ({ contents: [{ uri: "ui://app", mimeType: "text/html", text }] });
let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); });

describe("service workspace", () => {
  it("reads and auto-launches the App only on its visible tab, retaining the loaded document between tabs", async () => {
    const api = vi.fn(async () => resource("app"));
    const selected = server("one");
    let workspace!: ReturnType<typeof useServiceWorkspace>;
    function Probe({ active }: { active: boolean }) {
      workspace = useServiceWorkspace({ active, selectedId: selected.id, selected, playgroundApi: api as ApiClient, identityKey: "", initialTab: "connection" });
      return null;
    }
    const render = (active: boolean) => act(async () => root.render(managementQueries(React.createElement(Probe, { active }))));
    await render(true);
    expect(api).not.toHaveBeenCalled();
    expect(workspace.autoLaunch).toBe(false);
    await render(false);
    await act(async () => workspace.setServiceTab("app"));
    expect(api).not.toHaveBeenCalled();
    expect(workspace.autoLaunch).toBe(false);
    await render(true);
    expect(api).toHaveBeenCalledOnce();
    expect(workspace.autoLaunch).toBe(true);
    await act(async () => workspace.markAutoLaunched(workspace.selectedAppKey!));
    await act(async () => workspace.setServiceTab("tools"));
    await act(async () => workspace.setServiceTab("app"));
    expect(api).toHaveBeenCalledOnce();
    expect(workspace.appResource).toEqual(resource("app"));
    expect(workspace.autoLaunch).toBe(false);
  });

  it("keeps a requested tab while the deep-linked service is loading", async () => {
    let workspace!: ReturnType<typeof useServiceWorkspace>;
    const api = vi.fn(async () => resource("loaded")) as unknown as ApiClient;
    function Probe({ selected }: { selected?: ServerSnapshot }) {
      workspace = useServiceWorkspace({ selectedId: "one", selected, playgroundApi: api, identityKey: "caller", initialTab: "connection" });
      return null;
    }
    await act(async () => root.render(managementQueries(React.createElement(Probe))));
    expect(workspace.urlTab).toBe("connection");
    await act(async () => root.render(managementQueries(React.createElement(Probe, { selected: server("one") }))));
    expect(workspace.serviceTab).toBe("connection");
    await act(async () => workspace.requestTab("resources", "two"));
    await act(async () => root.render(managementQueries(React.createElement(Probe, { selected: server("two") }))));
    expect(workspace.serviceTab).toBe("resources");
  });

  it("cancels resource reads and hides old App documents when caller identity changes", async () => {
    const reads = [deferred<ReadResourceResult>(), deferred<ReadResourceResult>(), deferred<ReadResourceResult>()];
    const signals: AbortSignal[] = [];
    const api = vi.fn((_path: string, options: RequestInit) => {
      signals.push(options.signal as AbortSignal);
      return reads[signals.length - 1]!.promise;
    }) as unknown as ApiClient;
    let workspace!: ReturnType<typeof useServiceWorkspace>;
    const selected = server("one");
    function Probe({ identityKey }: { identityKey: string }) {
      workspace = useServiceWorkspace({ selectedId: "one", selected, playgroundApi: api, identityKey });
      return React.createElement("span", null, JSON.stringify(workspace.appResource));
    }
    await act(async () => root.render(managementQueries(React.createElement(Probe, { identityKey: "alice" }))));
    await act(async () => reads[0]!.resolve(resource("alice document")));
    expect(host.textContent).toContain("alice document");
    await act(async () => root.render(managementQueries(React.createElement(Probe, { identityKey: "bob" }))));
    expect(signals[0]!.aborted).toBe(true);
    expect(workspace.appResource).toBeUndefined();
    await act(async () => root.render(managementQueries(React.createElement(Probe, { identityKey: "carol" }))));
    expect(signals[1]!.aborted).toBe(true);
    await act(async () => reads[1]!.resolve(resource("late bob document")));
    expect(host.textContent).not.toContain("bob");
    await act(async () => reads[2]!.resolve(resource("carol document")));
    expect(host.textContent).toContain("carol document");
  });

  it("does not auto-invoke the same App entry when returning to its service", async () => {
    let workspace!: ReturnType<typeof useServiceWorkspace>;
    const api = vi.fn(async () => resource("app")) as unknown as ApiClient;
    function Probe({ selected }: { selected: ServerSnapshot }) {
      workspace = useServiceWorkspace({ selectedId: selected.id, selected, playgroundApi: api, identityKey: "caller" });
      return null;
    }
    await act(async () => root.render(managementQueries(React.createElement(Probe, { selected: server("one") }))));
    expect(workspace.autoLaunch).toBe(true);
    await act(async () => workspace.markAutoLaunched(workspace.selectedAppKey!));
    await act(async () => root.render(managementQueries(React.createElement(Probe, { selected: server("two") }))));
    expect(workspace.autoLaunch).toBe(true);
    await act(async () => root.render(managementQueries(React.createElement(Probe, { selected: server("one") }))));
    expect(workspace.autoLaunch).toBe(false);
  });
});
