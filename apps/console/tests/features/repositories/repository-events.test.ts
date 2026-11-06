// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { focusManager } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiError, type ApiClient } from "../../../src/api";
import type { RepositoryRuntime, RepositoryView } from "../../../src/model";
import { useRepositoryList } from "../../../src/features/repositories/use-repository-list";
import { useRepositoryRuntime } from "../../../src/features/repositories/use-repository-runtime";
import { managementQueries } from "../../helpers/management-queries";
import { TestEventSource } from "../../helpers/event-source";

let root: Root; let host: HTMLDivElement;
const api = vi.fn(); const onError = vi.fn();
let list: ReturnType<typeof useRepositoryList>;
let runtime: ReturnType<typeof useRepositoryRuntime>;
let visibility: ReturnType<typeof vi.spyOn>;
const repository = (id: string): RepositoryView => ({ spec: { id, url: `https://example.test/${id}`, ref: "main", enabled: true, auth: "https-token" } });
const summary = (id: string, commit = "current"): RepositoryRuntime => ({ repoId: id, sourceCommit: commit, buildCount: 0, deploymentCount: 0, hasActiveJobs: true, services: [], summary: { currentBuilds: 0, currentDeployments: 0, outdatedDeployments: 0, unknownDeployments: 0 } });
const frame = (revision: string, resources = ["repositories", "runtime", "builds", "deployments"], repoId = "alpha") => ({ revision, resources, repoId });
function Probe({ active = true, initialRepoId }: { active?: boolean; initialRepoId?: string }) {
  list = useRepositoryList(api as ApiClient, true, active, onError, initialRepoId);
  runtime = useRepositoryRuntime(api as ApiClient, active ? list.selectedRepoId : undefined, list.eventsLive);
  return React.createElement("output", null, runtime.overview?.sourceCommit ?? "loading");
}
const render = async (scope = "admin", active = true) => { await act(async () => root.render(managementQueries(React.createElement(Probe, { active }), scope))); };
const advance = async (ms = 40) => { await act(async () => { await vi.advanceTimersByTimeAsync(ms); }); };
const ready = async (revision = "ready") => {
  const source = TestEventSource.current();
  await act(async () => source.send("ready", frame(revision)));
  await advance();
  return source;
};
const paths = () => api.mock.calls.map(([path]) => String(path));
beforeEach(() => {
  vi.useFakeTimers(); focusManager.setFocused(true);
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  visibility = vi.spyOn(document, "visibilityState", "get").mockReturnValue("visible");
  vi.stubGlobal("EventSource", TestEventSource); TestEventSource.instances = [];
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
  api.mockReset(); onError.mockReset();
  api.mockImplementation(async (path: string) => {
    if (path === "/api/repositories") return [repository("alpha"), repository("beta")];
    if (path.endsWith("/runtime")) return summary(path.includes("/beta/") ? "beta" : "alpha");
    return [];
  });
});
afterEach(async () => {
  await act(async () => root.unmount()); host.remove();
  focusManager.setFocused(undefined); vi.useRealTimers(); vi.restoreAllMocks(); vi.unstubAllGlobals();
});

it("retains the deep-linked repository while its first catalog request is pending", async () => {
  let resolveCatalog!: (items: RepositoryView[]) => void;
  const catalog = new Promise<RepositoryView[]>((resolve) => { resolveCatalog = resolve; });
  api.mockImplementation(async (path: string) => path === "/api/repositories" ? catalog : path.endsWith("/runtime") ? summary("beta") : []);
  await act(async () => root.render(managementQueries(React.createElement(Probe, { initialRepoId: "beta" }))));
  expect(list.selectedRepoId).toBe("beta");
  await act(async () => resolveCatalog([repository("alpha"), repository("beta")]));
  expect(list.selectedRepoId).toBe("beta");
});

it("stops directory and runtime polling while a reliable stream is ready", async () => {
  await render();
  const source = await ready();
  expect(source.url).toBe("/api/events/repositories?repoId=alpha");
  expect(list.eventsLive).toBe(true);
  api.mockClear();
  await advance(61_000);
  expect(api).not.toHaveBeenCalled();
});

it("loads the directory on entry and refreshes it again after returning", async () => {
  await render("admin", false); expect(api).not.toHaveBeenCalled();
  await render(); expect(paths()).toContain("/api/repositories"); await ready();
  await render("admin", false); api.mockClear();
  await render(); expect(paths()).toContain("/api/repositories");
});

it("invalidates only the affected query families and deduplicates repeated revisions", async () => {
  await render(); const source = await ready(); api.mockClear();
  await act(async () => {
    source.send("changed", frame("build-2", ["builds", "runtime"]));
    source.send("changed", frame("build-2", ["builds", "runtime"]));
  });
  await advance();
  expect(paths().sort()).toEqual(["/api/builds?repoId=alpha&limit=50&offset=0", "/api/repositories/alpha/runtime"].sort());
  api.mockClear();
  await act(async () => source.send("changed", frame("directory-3", ["repositories"])));
  await advance();
  expect(paths()).toEqual(["/api/repositories"]);
});

it("falls back to polling on disconnect and resynchronizes even at the same reconnect revision", async () => {
  await render(); const source = await ready("same-version");
  await act(async () => source.fail()); await advance(); api.mockClear();
  expect(list.eventsLive).toBe(false);
  await advance(2_500);
  expect(paths()).toContain("/api/repositories/alpha/runtime");
  api.mockClear();
  await act(async () => source.send("ready", frame("same-version"))); await advance();
  expect(paths()).toContain("/api/repositories/alpha/runtime");
  expect(list.eventsLive).toBe(true); api.mockClear();
  await advance(61_000); expect(api).not.toHaveBeenCalled();
});

it("cancels an initial pending read before consuming the ready resynchronization", async () => {
  let resolveOld!: (value: RepositoryRuntime) => void; let oldSignal: AbortSignal | undefined; let first = true;
  const old = new Promise<RepositoryRuntime>((resolve) => { resolveOld = resolve; });
  api.mockImplementation(async (path: string, options: RequestInit) => {
    if (path === "/api/repositories") return [repository("alpha")];
    if (path.endsWith("/runtime")) {
      if (first) { first = false; oldSignal = options.signal as AbortSignal; return old; }
      return summary("alpha", "after-subscription");
    }
    return [];
  });
  await render(); await ready();
  expect(oldSignal?.aborted).toBe(true);
  expect(host.textContent).toBe("after-subscription");
  await act(async () => resolveOld(summary("alpha", "stale-before-subscription")));
  expect(host.textContent).toBe("after-subscription");
});

it("closes on visibility changes and requests fresh data when reopened", async () => {
  await render(); const previous = await ready();
  visibility.mockReturnValue("hidden"); focusManager.setFocused(false);
  await act(async () => document.dispatchEvent(new Event("visibilitychange")));
  expect(previous.close).toHaveBeenCalled(); expect(list.eventsLive).toBe(false); api.mockClear();
  await advance(61_000); expect(api).not.toHaveBeenCalled();
  visibility.mockReturnValue("visible");
  await act(async () => { focusManager.setFocused(true); document.dispatchEvent(new Event("visibilitychange")); });
  const next = TestEventSource.current(); expect(next).not.toBe(previous);
  await ready("visible-again"); expect(list.eventsLive).toBe(true);
});

it("ignores old stream callbacks after the Console provider is replaced", async () => {
  await render("old-console"); const previous = await ready();
  await render("new-console"); expect(previous.close).toHaveBeenCalled();
  await ready("new-console-ready"); api.mockClear();
  await act(async () => previous.send("changed", frame("old-console")));
  await advance(); expect(api).not.toHaveBeenCalled();
});

it("clears unavailable reads after a stream access change", async () => {
  await render(); const source = await ready();
  api.mockImplementation(async () => { throw new ApiError("Unavailable", 401); });
  await act(async () => source.send("access-changed", {}));
  expect(source.close).toHaveBeenCalled(); expect(list.eventsLive).toBe(false);
  expect(runtime.overview).toBeUndefined();
});

it("keeps compatibility polling when an older Manager permanently rejects SSE", async () => {
  await render(); const source = TestEventSource.current();
  await act(async () => source.fail(true)); await advance(); api.mockClear();
  await advance(30_000);
  expect(paths()).toContain("/api/repositories"); expect(list.eventsLive).toBe(false);
  expect(TestEventSource.current()).not.toBe(source);
});

it("recovers the event stream after a malformed frame without requiring a tab switch", async () => {
  await render();
  const source = await ready();
  await act(async () => source.send("changed", frame("bad", ["unknown"])));
  expect(source.close).toHaveBeenCalled();
  expect(list.eventsLive).toBe(false);
  await advance(30_000);
  const next = await ready("after-invalid-frame");
  expect(next).not.toBe(source);
  expect(list.eventsLive).toBe(true);
  api.mockClear();
  await advance(61_000);
  expect(api).not.toHaveBeenCalled();
});

it("does not turn a catalog resync cancellation into a visible operation failure", async () => {
  await render(); const source = await ready();
  let first = true;
  api.mockImplementation(async (path: string) => {
    if (path === "/api/repositories" && first) { first = false; return new Promise(() => {}); }
    if (path === "/api/repositories") return [repository("alpha"), repository("beta")];
    return path.endsWith("/runtime") ? summary("alpha") : [];
  });
  let manual!: Promise<void>;
  await act(async () => { manual = list.loadRepos(); }); onError.mockClear();
  await act(async () => source.send("changed", frame("catalog-resync", ["repositories"])));
  await advance(); await act(async () => manual);
  expect(onError.mock.calls.every(([message]) => message === undefined)).toBe(true);
});
