// @vitest-environment jsdom
import React, { act, useCallback, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi, type MockInstance } from "vitest";
import type { PlatformMode } from "../../../src/model";
import type { ConsoleLocation, ConsoleSection, ServiceTab } from "../../../src/app/navigation/console-location";
import { useConsoleNavigation } from "../../../src/app/navigation/use-console-navigation";

function deferred() {
  let resolve!: () => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<void>((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}

const initial: ConsoleLocation = { section: "servers", serviceId: "cached", tab: "tools" };
const callbacks = { stopApp: vi.fn<() => Promise<void>>(async () => undefined), refresh: vi.fn<() => Promise<void>>(async () => undefined), navigated: vi.fn(), error: vi.fn(), requestTab: vi.fn() };
let current: ReturnType<typeof useConsoleNavigation> & {
  location: ConsoleLocation;
  setService: (id?: string) => void;
  setTab: (tab: ServiceTab) => void;
};
function Harness({ start = initial, platformMode }: { start?: ConsoleLocation; platformMode?: PlatformMode }) {
  const [location, setLocation] = useState(start);
  const setSection = useCallback((section: ConsoleSection) => setLocation((value) => ({ ...value, section })), []);
  const setServiceId = useCallback((serviceId?: string) => setLocation((value) => ({ ...value, serviceId, tab: value.serviceId === serviceId ? value.tab : undefined })), []);
  const setRepoId = useCallback((repoId?: string) => setLocation((value) => ({ ...value, repoId })), []);
  const setMcpId = useCallback((mcpId?: string) => setLocation((value) => ({ ...value, mcpId })), []);
  const requestTab = useCallback((tab: ServiceTab, id: string) => {
    callbacks.requestTab(tab, id);
    setLocation((value) => ({ ...value, tab }));
  }, []);
  const actions = useConsoleNavigation({ section: location.section, serviceId: location.serviceId, serviceTab: location.tab,
    repoId: location.repoId, mcpId: location.mcpId, setSection, setServiceId, setRepoId, setMcpId, requestServiceTab: requestTab,
    platformMode, stopApp: callbacks.stopApp, refreshServices: callbacks.refresh,
    onNavigated: callbacks.navigated, onError: callbacks.error });
  current = { ...actions, location, setService: setServiceId, setTab: (tab) => setLocation((value) => ({ ...value, tab })) };
  return React.createElement("output", null, `${location.section}:${location.serviceId ?? ""}:${location.repoId ?? ""}:${location.tab ?? ""}`);
}

let root: Root;
let host: HTMLDivElement;
let push: MockInstance<History["pushState"]>;
let replace: MockInstance<History["replaceState"]>;
const render = async (props: React.ComponentProps<typeof Harness> = {}) => { await act(async () => root.render(React.createElement(Harness, props))); };
async function replay(search: string) {
  window.history.replaceState(null, "", `/console${search}#workspace`);
  replace.mockClear(); push.mockClear();
  await act(async () => { window.dispatchEvent(new PopStateEvent("popstate")); });
}
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  window.history.replaceState(null, "", "/console?service=cached&tab=tools#workspace");
  for (const callback of Object.values(callbacks)) callback.mockClear();
  callbacks.stopApp.mockImplementation(async () => undefined);
  callbacks.refresh.mockImplementation(async () => undefined);
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
  push = vi.spyOn(window.history, "pushState"); replace = vi.spyOn(window.history, "replaceState");
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); vi.restoreAllMocks(); });

describe("Console explicit and default navigation", () => {
  it("replaces automatic defaults and tab changes instead of adding history entries", async () => {
    window.history.replaceState(null, "", "/console#workspace");
    await render({ start: { section: "servers" } });
    replace.mockClear(); push.mockClear();
    await act(async () => current.setService("默认/服务"));
    expect(replace).toHaveBeenCalledTimes(1);
    expect(push).not.toHaveBeenCalled();
    await act(async () => current.setTab("resources"));
    expect(replace).toHaveBeenCalledTimes(2);
    expect(new URLSearchParams(window.location.search).get("tab")).toBe("resources");
    expect(window.location.hash).toBe("#workspace");
  });

  it("pushes explicit service, section and repository choices", async () => {
    await render(); push.mockClear();
    await act(async () => current.selectService("next/天气"));
    expect(push).toHaveBeenCalledTimes(1);
    expect(new URLSearchParams(window.location.search).get("service")).toBe("next/天气");
    await act(async () => current.selectRepository("repo?one"));
    expect(push).toHaveBeenCalledTimes(2);
    expect(new URLSearchParams(window.location.search).get("repo")).toBe("repo?one");
    await act(async () => current.selectRepository("repo&two"));
    expect(push).toHaveBeenCalledTimes(3);
    await act(async () => current.selectSection("settings"));
    expect(push).toHaveBeenCalledTimes(4);
    expect(callbacks.navigated).toHaveBeenCalledTimes(4);
  });

  it("opens a requested service panel after the current App has stopped", async () => {
    const stop = deferred(); callbacks.stopApp.mockReturnValue(stop.promise);
    await render({ start: { section: "marketplace", mcpId: "directory-entry" } });
    let navigation!: Promise<void>;
    await act(async () => { navigation = current.selectService("invoice", "connection"); });
    expect(current.location.section).toBe("marketplace");
    expect(callbacks.requestTab).not.toHaveBeenCalled();
    await act(async () => stop.resolve()); await navigation;
    expect(current.location).toMatchObject({ section: "servers", serviceId: "invoice", tab: "connection" });
    expect(callbacks.requestTab).toHaveBeenCalledWith("connection", "invoice");
    expect(new URLSearchParams(window.location.search).get("tab")).toBe("connection");
  });

  it("shows the cached service workspace before its background refresh completes", async () => {
    const refresh = deferred(); callbacks.refresh.mockReturnValue(refresh.promise);
    await render({ start: { section: "settings", serviceId: "cached" } });
    await act(async () => current.selectSection("servers"));
    expect(host.textContent).toContain("servers:cached");
    expect(callbacks.refresh).toHaveBeenCalledTimes(1);
    expect(callbacks.navigated).toHaveBeenCalledTimes(1);
    await act(async () => refresh.resolve());
  });

  it("keeps market list and source detail choices as separate history entries", async () => {
    await render(); push.mockClear();
    await act(async () => current.selectSection("marketplace"));
    await act(async () => current.selectMarketEntry("repository:one:invoice"));
    expect(current.location.mcpId).toBe("repository:one:invoice");
    expect(new URLSearchParams(window.location.search).get("mcp")).toBe("repository:one:invoice");
    await act(async () => current.selectMarketEntry());
    expect(current.location.mcpId).toBeUndefined();
    expect(window.location.search).toBe("?section=marketplace");
    expect(push).toHaveBeenCalledTimes(3);
  });
});

describe("Console asynchronous browser-history replay", () => {
  it("restores market detail and list selection during Back/Forward replay", async () => {
    await render();
    await replay("?section=marketplace&mcp=repository%3Aone%3Ainvoice");
    expect(current.location.section).toBe("marketplace");
    expect(current.location.mcpId).toBe("repository:one:invoice");
    await replay("?section=marketplace");
    expect(current.location.mcpId).toBeUndefined();
    expect(push).not.toHaveBeenCalled();
    expect(replace).not.toHaveBeenCalled();
  });
  it("keeps the browser URL while App shutdown and unrelated tab updates are pending", async () => {
    const stop = deferred(); callbacks.stopApp.mockReturnValue(stop.promise);
    await render();
    await replay("?service=previous&tab=resources");
    expect(current.location.serviceId).toBe("cached");
    await act(async () => current.setTab("connection"));
    expect(window.location.search).toBe("?service=previous&tab=resources");
    expect(push).not.toHaveBeenCalled(); expect(replace).not.toHaveBeenCalled();
    await act(async () => stop.resolve());
    expect(current.location.serviceId).toBe("previous");
    expect(current.location.tab).toBe("resources");
    expect(callbacks.requestTab).toHaveBeenCalledWith("resources", "previous");
    expect(push).not.toHaveBeenCalled(); expect(replace).not.toHaveBeenCalled();
  });

  it("applies only the last rapid Back/Forward replay when shutdowns finish out of order", async () => {
    const back = deferred(), forward = deferred();
    callbacks.stopApp.mockReturnValueOnce(back.promise).mockReturnValueOnce(forward.promise);
    await render();
    await replay("?service=back&tab=resources");
    await replay("?section=repositories&repo=forward");
    await act(async () => forward.resolve());
    expect(current.location.section).toBe("repositories");
    expect(current.location.repoId).toBe("forward");
    await act(async () => back.resolve());
    expect(current.location.section).toBe("repositories");
    expect(window.location.search).toBe("?section=repositories&repo=forward");
    expect(callbacks.navigated).toHaveBeenCalledTimes(1);
    expect(push).not.toHaveBeenCalled();
  });

  it("lets the latest explicit navigation supersede an older pending replay", async () => {
    const old = deferred(), latest = deferred();
    callbacks.stopApp.mockReturnValueOnce(old.promise).mockReturnValueOnce(latest.promise);
    await render();
    await replay("?service=old");
    let navigation!: Promise<void>;
    await act(async () => { navigation = current.selectService("latest"); });
    await act(async () => latest.resolve()); await navigation;
    await act(async () => old.resolve());
    expect(current.location.serviceId).toBe("latest");
    expect(new URLSearchParams(window.location.search).get("service")).toBe("latest");
    expect(callbacks.navigated).toHaveBeenCalledTimes(1);
  });

  it("restores the visible URL and reports shutdown errors without changing selection", async () => {
    const stop = deferred(); callbacks.stopApp.mockReturnValue(stop.promise);
    await render(); await replay("?service=previous");
    await act(async () => stop.reject(new Error("App shutdown failed")));
    expect(current.location.serviceId).toBe("cached");
    expect(window.location.search).toBe("?service=cached&tab=tools");
    expect(callbacks.error).toHaveBeenCalledWith("App shutdown failed");
    expect(callbacks.navigated).not.toHaveBeenCalled();
  });

  it("restores the latest visible tab if shutdown fails after a tab changed during replay", async () => {
    const stop = deferred(); callbacks.stopApp.mockReturnValue(stop.promise);
    await render(); await replay("?service=previous");
    await act(async () => current.setTab("connection"));
    await act(async () => stop.reject(new Error("App shutdown failed")));
    expect(current.location.tab).toBe("connection");
    expect(window.location.search).toBe("?service=cached&tab=connection");
    expect(push).not.toHaveBeenCalled();
  });
});

describe("Console navigation hosting boundaries", () => {
  const noRepositories = { capabilities: { repositories: false } } as PlatformMode;
  it("replaces a repository deep link when repository hosting is unavailable", async () => {
    window.history.replaceState(null, "", "/console?section=repositories&repo=private");
    push.mockClear(); replace.mockClear();
    await render({ platformMode: noRepositories });
    expect(window.location.search).toBe("?service=cached&tab=tools");
    expect(push).not.toHaveBeenCalled();
    expect(replace).toHaveBeenCalledTimes(1);
  });
  it.each(["marketplace", "publications", "observability", "settings"] as const)("opens %s without an account role", async (section) => {
    await render(); push.mockClear();
    await act(async () => current.selectSection(section));
    expect(current.location.section).toBe(section);
    expect(push.mock.calls.some(([, , url]) => String(url).includes(`section=${section}`))).toBe(true);
  });

  it("rejects repository navigation in a mode without repository hosting", async () => {
    await render({ platformMode: noRepositories }); push.mockClear();
    await act(async () => current.selectRepository("private"));
    expect(current.location.section).toBe("servers");
    expect(push.mock.calls.some(([, , url]) => String(url).includes("section=repositories"))).toBe(false);
  });

  it("opens settings after an asynchronous App shutdown without account state", async () => {
    const stop = deferred(); callbacks.stopApp.mockReturnValue(stop.promise);
    await render();
    let navigation!: Promise<void>;
    await act(async () => { navigation = current.selectSection("settings"); });
    await render(); push.mockClear();
    await act(async () => stop.resolve()); await navigation;
    expect(current.location.section).toBe("settings");
    expect(push.mock.calls.some(([, , url]) => String(url).includes("section=settings"))).toBe(true);
  });

  it("does not apply an old repository destination after hosting mode changes during shutdown", async () => {
    const stop = deferred(); callbacks.stopApp.mockReturnValue(stop.promise);
    await render();
    let navigation!: Promise<void>;
    await act(async () => { navigation = current.selectRepository("private"); });
    await render({ platformMode: noRepositories }); push.mockClear();
    await act(async () => stop.resolve()); await navigation;
    expect(current.location.section).toBe("servers");
    expect(push.mock.calls.some(([, , url]) => String(url).includes("section=repositories"))).toBe(false);
  });
});
