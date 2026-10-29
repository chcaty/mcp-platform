// @vitest-environment jsdom
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ApiClient, RepositoryView } from "../../../src/model";
import { RepositorySettings } from "../../../src/features/settings/repository-settings";

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); vi.unstubAllGlobals(); });

it("distinguishes a failed repository read from an empty catalog and supports retry", async () => {
  let reject!: (reason: unknown) => void;
  const first = new Promise<never>((_yes, no) => { reject = no; });
  const api = vi.fn().mockImplementationOnce(() => first).mockResolvedValue([]);
  await act(async () => root.render(React.createElement(RepositorySettings, {
    api: api as ApiClient, repositoriesManaged: true, onRepositoriesChanged: () => undefined,
  })));
  expect(host.textContent).toContain("正在加载仓库");
  expect(host.textContent).not.toContain("配置文件中暂无仓库");
  await act(async () => reject(new Error("offline")));
  expect(host.textContent).toContain("仓库加载失败");
  expect(host.textContent).not.toContain("配置文件中暂无仓库");
  const retry = Array.from(host.querySelectorAll("button")).find((button) => button.textContent === "重试加载");
  await act(async () => retry!.click());
  expect(host.textContent).toContain("配置文件中暂无仓库");
  expect(host.textContent).not.toContain("仓库加载失败");
});

it("notifies explicit repository removal before refreshing the shared list", async () => {
  let entries: RepositoryView[] = [{ spec: { id: "repo", url: "https://example.test/repo", ref: "main", auth: "https-token", enabled: true } }];
  const order: string[] = [];
  const api = vi.fn(async (_path: string, options?: RequestInit) => {
    if (options?.method === "DELETE") { entries = []; return { ok: true }; }
    return entries;
  });
  const removed = vi.fn(async (id: string) => { order.push(`removed:${id}`); });
  const refreshed = vi.fn(async () => { order.push("refreshed"); });
  await act(async () => root.render(React.createElement(RepositorySettings, {
    api: api as ApiClient, repositoriesManaged: false, onRepositoriesChanged: refreshed, onRepositoryRemoved: removed,
  })));
  const remove = [...host.querySelectorAll("button")].find((button) => button.textContent === "删除");
  expect(remove).toBeDefined();
  await act(async () => remove!.click());
  const confirm = [...document.querySelectorAll("button")].find((button) => button.textContent === "删除仓库");
  expect(confirm).toBeDefined();
  await act(async () => confirm!.click());
  expect(removed).toHaveBeenCalledExactlyOnceWith("repo");
  expect(refreshed).toHaveBeenCalledOnce();
  expect(order).toEqual(["removed:repo", "refreshed"]);
  expect(host.textContent).toContain("还没有注册的仓库");
});
