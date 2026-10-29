// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ApiClient, RepositoryView } from "../../../src/model";
import { useRepositoryList } from "../../../src/features/repositories/use-repository-list";
import { managementQueries } from "../../helpers/management-queries";

let host: HTMLDivElement;
let root: Root;
let current: ReturnType<typeof useRepositoryList>;
const reportError = vi.fn();
const one: RepositoryView = { spec: { id: "one", url: "https://example.test/one", ref: "main", auth: "https-token", enabled: true } };
const two: RepositoryView = { spec: { ...one.spec, id: "two", url: "https://example.test/two" } };
function Harness({ api, initialId }: { api: ApiClient; initialId?: string }) {
  current = useRepositoryList(api, true, true, reportError, initialId);
  return React.createElement("output", null, current.selectedRepoId);
}
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div"); document.body.append(host); root = createRoot(host); vi.clearAllMocks();
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); vi.unstubAllGlobals(); });
async function render(api: ApiClient, initialId?: string) {
  await act(async () => root.render(managementQueries(React.createElement(Harness, { api, initialId }))));
}

it("keeps an explicit missing deep link instead of silently selecting an unrelated repository", async () => {
  await render(vi.fn(async () => [one, two]) as ApiClient, "removed");
  expect(current.reposReady).toBe(true);
  expect(current.selectedRepoId).toBe("removed");
  expect(current.repos.map((repo) => repo.spec.id)).toEqual(["one", "two"]);
});

it("does not subscribe to runtime events for a missing repository ID", async () => {
  const urls: string[] = [];
  vi.stubGlobal("EventSource", class {
    static CLOSED = 2;
    readyState = 0;
    onerror = null;
    constructor(url: string) { urls.push(url); }
    addEventListener() {}
    close() {}
  });
  await render(vi.fn(async () => [one, two]) as ApiClient, "removed");
  expect(urls.length).toBeGreaterThan(0);
  expect(urls.every((url) => url === "/api/events/repositories")).toBe(true);
  expect(current.selectedRepoId).toBe("removed");
});

it("chooses a default only when no repository was explicitly selected", async () => {
  await render(vi.fn(async () => [one, two]) as ApiClient);
  expect(current.selectedRepoId).toBe("one");
  await act(async () => current.setSelectedRepoId("missing"));
  expect(current.selectedRepoId).toBe("missing");
  await act(async () => current.setSelectedRepoId(undefined));
  expect(current.selectedRepoId).toBe("one");
});

it("retains a selected repository ID when a background list no longer contains it", async () => {
  let entries = [one, two];
  await render(vi.fn(async () => entries) as ApiClient, "one");
  entries = [two];
  await act(async () => current.loadRepos());
  expect(current.selectedRepoId).toBe("one");
  expect(current.repos.map((repo) => repo.spec.id)).toEqual(["two"]);
});

it("clears explicit deletion and cancels a stale list read before it can restore the removed repository", async () => {
  let resolve!: (entries: RepositoryView[]) => void;
  const pending = new Promise<RepositoryView[]>((done) => { resolve = done; });
  let reads = 0;
  const api = vi.fn(async () => ++reads === 1 ? [one, two] : pending) as ApiClient;
  await render(api, "one");
  let refresh!: Promise<void>;
  await act(async () => { refresh = current.loadRepos(); });
  await act(async () => current.forgetRepository("one"));
  expect(current.selectedRepoId).toBe("two");
  expect(current.repos.map((repo) => repo.spec.id)).toEqual(["two"]);
  await act(async () => resolve([one, two]));
  await refresh;
  expect(current.repos.map((repo) => repo.spec.id)).toEqual(["two"]);
  expect(current.selectedRepoId).toBe("two");
});
