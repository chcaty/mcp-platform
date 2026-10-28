// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { focusManager, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiError, type ApiClient } from "../../src/api";
import { managementScope } from "../../src/app/management-queries";
import type { PlatformAccount } from "../../src/app/platform-auth";
import type { RepositoryRuntime } from "../../src/model";
import { useRepositoryRuntime } from "../../src/features/repositories/use-repository-runtime";
import { managementQueries } from "../helpers/management-queries";

function deferred<T>() {
  let resolve!: (value: T) => void; let reject!: (reason: unknown) => void;
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}
const account: PlatformAccount = { id: "admin-1", username: "admin", role: "admin", enabled: true, mcpIds: [], createdAt: "2026-10-10T00:00:00Z", updatedAt: "2026-10-10T00:00:00Z" };
const overview = (commit: string): RepositoryRuntime => ({ repoId: "repo", sourceCommit: commit, buildCount: 0, deploymentCount: 0, hasActiveJobs: false, services: [], summary: { currentBuilds: 0, currentDeployments: 0, outdatedDeployments: 0, unknownDeployments: 0 } });
let root: Root; let host: HTMLDivElement; let client: QueryClient;
let snapshot: ReturnType<typeof useRepositoryRuntime>;
const api = vi.fn();
function Probe() {
  client = useQueryClient();
  snapshot = useRepositoryRuntime(api as ApiClient, "repo");
  return React.createElement("output", null, snapshot.overview?.sourceCommit ?? "loading");
}
const render = async (scope = managementScope(account), children = React.createElement(Probe)) => {
  await act(async () => { root.render(managementQueries(children, scope)); });
};
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div"); document.body.append(host); root = createRoot(host); api.mockReset();
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); focusManager.setFocused(undefined); vi.useRealTimers(); });

it.each([
  { label: "another account", next: { ...account, id: "admin-2" } },
  { label: "changed permissions", next: { ...account, role: "project" as const, mcpIds: ["assigned"] } },
])("aborts and clears cached data for $label", async ({ next }) => {
  const pending = deferred<RepositoryRuntime>(); let signal: AbortSignal | undefined;
  let first = true;
  api.mockImplementation(async (path: string, options: RequestInit) => {
    if (!path.endsWith("/runtime")) return [];
    if (first) { first = false; signal = options.signal as AbortSignal; return pending.promise; }
    return overview("new-account");
  });
  await render(); const previous = client;
  await render(managementScope(next));
  expect(signal?.aborted).toBe(true);
  expect(previous.getQueryCache().getAll()).toHaveLength(0);
  expect(client).not.toBe(previous);
  expect(host.textContent).toBe("new-account");
  await act(async () => pending.resolve(overview("private-old-result")));
  expect(host.textContent).toBe("new-account");
  expect(JSON.stringify(client.getQueryData(["management", managementScope(next), "repository", "repo", "runtime"]))).not.toContain("private-old-result");
});

it("deduplicates concurrent observers and shares equal background results", async () => {
  api.mockImplementation(async (path: string) => path.endsWith("/runtime") ? overview("same") : []);
  await render(undefined, React.createElement(React.Fragment, null, React.createElement(Probe), React.createElement(Probe)));
  expect(api).toHaveBeenCalledTimes(3);
  const previous = snapshot.overview;
  await act(async () => snapshot.loadRuntime());
  expect(api).toHaveBeenCalledTimes(6);
  expect(snapshot.overview).toBe(previous);
  expect(snapshot.runtimeBusy).toBe(false);
});

it("recovers after React StrictMode replays the provider effects", async () => {
  api.mockImplementation(async (path: string) => path.endsWith("/runtime") ? overview("strict") : []);
  await act(async () => { root.render(React.createElement(React.StrictMode, null, managementQueries(React.createElement(Probe)))); });
  expect(host.textContent).toBe("strict");
});

it("keeps the last good data and controls stable while a background refresh fails", async () => {
  const pending = deferred<RepositoryRuntime>(); let refreshing = false;
  api.mockImplementation(async (path: string) => path.endsWith("/runtime") ? refreshing ? pending.promise : overview("retained") : []);
  await render(); refreshing = true;
  let request!: Promise<void>;
  await act(async () => { request = snapshot.loadRuntime(); });
  expect(snapshot.runtimeBusy).toBe(false);
  expect(host.textContent).toBe("retained");
  await act(async () => { pending.reject(new ApiError("Unavailable", 503)); await request; });
  expect(snapshot.runtimeError).toContain("HTTP 503");
  expect(host.textContent).toBe("retained");
});

it.each([403, 404])("hides previously cached data and refreshes the account after HTTP %i", async (status) => {
  let denied = false;
  api.mockImplementation(async (path: string) => {
    if (!path.endsWith("/runtime")) return [];
    if (denied) throw new ApiError(status === 404 ? "Unknown repository" : "Scope denied", status);
    return overview("private-source");
  });
  await render();
  expect(host.textContent).toBe("private-source");
  const changed = vi.fn(); window.addEventListener("mcp-platform-auth-changed", changed);
  try {
    denied = true;
    await act(async () => snapshot.loadRuntime());
    expect(host.textContent).not.toContain("private-source");
    expect(snapshot.overview).toBeUndefined();
    expect(snapshot.visibleBuilds).toHaveLength(0);
    expect(changed).toHaveBeenCalled();
  } finally { window.removeEventListener("mcp-platform-auth-changed", changed); }
});

it("does not partition the same permission set by MCP ordering or profile edits", () => {
  const project = { ...account, role: "project" as const, mcpIds: ["one", "two"] };
  expect(managementScope(project)).toBe(managementScope({ ...project, mcpIds: ["two", "one"], displayName: "Renamed", updatedAt: "later" }));
});

it("polls a legacy cloning build at the active interval without overlapping reads", async () => {
  vi.useFakeTimers(); focusManager.setFocused(true);
  api.mockImplementation(async (path: string) => {
    if (path.endsWith("/runtime")) throw new ApiError("Unknown route", 404);
    return path.startsWith("/api/builds?") ? [{ id: "b", repoId: "repo", mcpId: "mcp", ref: "", imageRepository: "", tag: "", phase: "cloning", createdAt: "2026" }] : [];
  });
  await render();
  const reads = () => api.mock.calls.filter(([path]) => String(path).startsWith("/api/builds?"));
  expect(reads()).toHaveLength(1);
  await act(async () => { await vi.advanceTimersByTimeAsync(2_499); });
  expect(reads()).toHaveLength(1);
  await act(async () => { await vi.advanceTimersByTimeAsync(1); });
  expect(reads()).toHaveLength(2);
});
